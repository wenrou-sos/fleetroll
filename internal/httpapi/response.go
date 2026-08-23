package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"fleetroll/internal/domain"
)

type successEnvelope struct {
	Data any `json:"data"`
}

type errorBody struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

type errorEnvelope struct {
	Error     errorBody `json:"error"`
	RequestID string    `json:"request_id,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeData(w http.ResponseWriter, status int, value any) {
	writeJSON(w, status, successEnvelope{Data: value})
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	body := errorBody{Code: "internal_error", Message: "the request could not be completed"}
	if value, ok := domain.AsError(err); ok {
		body = errorBody{Code: value.Code, Message: value.Message, Fields: value.Fields}
		switch value.Kind {
		case domain.ErrorValidation:
			status = http.StatusBadRequest
		case domain.ErrorNotFound:
			status = http.StatusNotFound
		case domain.ErrorConflict, domain.ErrorState:
			status = http.StatusConflict
		case domain.ErrorInternal:
			status = http.StatusInternalServerError
		}
	}
	writeJSON(w, status, errorEnvelope{Error: body, RequestID: requestIDFrom(r.Context())})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, limit int64, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return domain.Validation("request_too_large", "request body is too large", nil)
		}
		if errors.Is(err, io.EOF) {
			return domain.Validation("empty_request", "request body is required", nil)
		}
		return domain.Validation("invalid_json", "request body is invalid JSON", map[string]string{"body": err.Error()})
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return domain.Validation("invalid_json", "request body must contain one JSON value", nil)
	}
	return nil
}

func parsePage(r *http.Request) (int, int, error) {
	limit := 100
	offset := 0
	var err error
	if value := r.URL.Query().Get("limit"); value != "" {
		limit, err = strconv.Atoi(value)
		if err != nil || limit <= 0 {
			return 0, 0, domain.Validation("invalid_limit", "limit must be a positive integer", nil)
		}
	}
	if value := r.URL.Query().Get("offset"); value != "" {
		offset, err = strconv.Atoi(value)
		if err != nil || offset < 0 {
			return 0, 0, domain.Validation("invalid_offset", "offset must be a non-negative integer", nil)
		}
	}
	return limit, offset, nil
}

func actor(r *http.Request) string {
	return domain.NormalizeActor(r.Header.Get("X-Actor"))
}

func pathID(r *http.Request, name string) (string, error) {
	value := strings.TrimSpace(r.PathValue(name))
	if value == "" {
		return "", domain.Validation("missing_path_id", name+" is required", nil)
	}
	return value, nil
}
