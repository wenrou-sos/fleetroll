package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"fleetroll/internal/clock"
	"fleetroll/internal/domain"
	"fleetroll/internal/store"
)

type contextKey string

const requestIDKey contextKey = "request_id"

var requestCounter atomic.Uint64

type middleware struct {
	logger         *slog.Logger
	repo           store.Repository
	clock          clock.Clock
	requestTimeout time.Duration
	maxBodyBytes   int64
}

func (m middleware) wrap(next http.Handler) http.Handler {
	return m.recoverPanic(m.requestID(m.accessLog(m.timeout(m.idempotency(next)))))
}

func (m middleware) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if id == "" || len(id) > 100 {
			id = "req_" + time.Now().UTC().Format("20060102T150405.000000000") + "_" +
				strings.ToLower(strconv.FormatUint(requestCounter.Add(1), 36))
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey, id)))
	})
}

func requestIDFrom(ctx context.Context) string {
	value, _ := ctx.Value(requestIDKey).(string)
	return value
}

func (m middleware) timeout(next http.Handler) http.Handler {
	return http.TimeoutHandler(next, m.requestTimeout, `{"error":{"code":"request_timeout","message":"request timed out"}}`)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(body []byte) (int, error) {
	if r.status == 0 {
		r.WriteHeader(http.StatusOK)
	}
	count, err := r.ResponseWriter.Write(body)
	r.bytes += count
	return count, err
}

func (m middleware) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		m.logger.Info("http request",
			"request_id", requestIDFrom(r.Context()),
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"bytes", recorder.bytes,
			"duration_ms", time.Since(started).Milliseconds(),
		)
	})
}

func (m middleware) recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				m.logger.Error("http panic", "request_id", requestIDFrom(r.Context()),
					"panic", recovered, "stack", string(debug.Stack()))
				writeError(w, r, domain.Internal("request handler panicked", nil))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (m middleware) idempotency(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if key == "" {
			next.ServeHTTP(w, r)
			return
		}
		if len(key) < 8 || len(key) > 128 {
			writeError(w, r, domain.Validation("invalid_idempotency_key", "idempotency key must contain 8-128 characters", nil))
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, m.maxBodyBytes+1))
		if err != nil {
			writeError(w, r, domain.Validation("invalid_request_body", "request body could not be read", nil))
			return
		}
		if int64(len(body)) > m.maxBodyBytes {
			writeError(w, r, domain.Validation("request_too_large", "request body is too large", nil))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		sum := sha256.Sum256(body)
		hash := hex.EncodeToString(sum[:])
		scope := r.Method + " " + r.URL.Path
		record, findErr := m.repo.GetIdempotency(r.Context(), scope, key)
		if findErr == nil {
			if record.RequestHash != hash {
				writeError(w, r, domain.Conflict("idempotency_key_reused", "idempotency key was used with a different request body"))
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Idempotency-Replayed", "true")
			w.WriteHeader(record.StatusCode)
			_, _ = w.Write(record.ResponseBody)
			return
		}
		if !domain.IsNotFound(findErr) {
			writeError(w, r, findErr)
			return
		}
		buffer := &bufferedResponse{header: make(http.Header)}
		next.ServeHTTP(buffer, r)
		status := buffer.status
		if status == 0 {
			status = http.StatusOK
		}
		now := m.clock.Now()
		saveErr := m.repo.SaveIdempotency(r.Context(), store.IdempotencyRecord{
			Scope: scope, Key: key, RequestHash: hash, StatusCode: status,
			ResponseBody: append([]byte(nil), buffer.body.Bytes()...), CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour),
		})
		if saveErr != nil {
			writeError(w, r, saveErr)
			return
		}
		copyHeader(w.Header(), buffer.header)
		w.WriteHeader(status)
		_, _ = w.Write(buffer.body.Bytes())
	})
}

type bufferedResponse struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (b *bufferedResponse) Header() http.Header { return b.header }

func (b *bufferedResponse) WriteHeader(status int) {
	if b.status == 0 {
		b.status = status
	}
}

func (b *bufferedResponse) Write(value []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	return b.body.Write(value)
}

func copyHeader(destination, source http.Header) {
	for key, values := range source {
		for _, value := range values {
			destination.Add(key, value)
		}
	}
}
