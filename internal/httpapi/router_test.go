package httpapi

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fleetroll/internal/clock"
	"fleetroll/internal/service"
	"fleetroll/internal/store"
)

func testRouter(t *testing.T) http.Handler {
	t.Helper()
	database, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "http.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close test database: %v", err)
		}
	})
	wallClock := clock.System{}
	deps := service.Dependencies{Repository: database, Transactor: database}
	return NewRouter(Services{
		Devices:        service.NewDeviceService(deps, wallClock),
		Configurations: service.NewConfigurationService(deps, wallClock, 4096),
		Rollouts:       service.NewRolloutService(deps, wallClock),
		Queries:        service.NewQueryService(database, wallClock, time.Minute),
	}, Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Repository: database,
		Clock: wallClock, RequestTimeout: 5 * time.Second, MaxBodyBytes: 64 * 1024,
	})
}

func TestHealthReadinessAndFrontend(t *testing.T) {
	router := testRouter(t)
	for _, path := range []string{"/healthz", "/readyz"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", path, response.Code, response.Body.String())
		}
	}
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "FleetRoll") {
		t.Fatalf("frontend status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestDeviceCreationIdempotency(t *testing.T) {
	router := testRouter(t)
	body := []byte(`{"id":"gateway-01","name":"Gateway 01","labels":{"site":"lab"}}`)
	first := performRequest(router, http.MethodPost, "/api/devices", body, "device-create-0001")
	if first.Code != http.StatusCreated {
		t.Fatalf("first status=%d body=%s", first.Code, first.Body.String())
	}
	replayed := performRequest(router, http.MethodPost, "/api/devices", body, "device-create-0001")
	if replayed.Code != http.StatusCreated || replayed.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("replay status=%d replay=%q body=%s", replayed.Code,
			replayed.Header().Get("Idempotency-Replayed"), replayed.Body.String())
	}
	if replayed.Body.String() != first.Body.String() {
		t.Fatalf("replayed body differs:\nfirst=%s\nreplay=%s", first.Body.String(), replayed.Body.String())
	}
	different := []byte(`{"id":"gateway-02","name":"Gateway 02","labels":{"site":"lab"}}`)
	conflict := performRequest(router, http.MethodPost, "/api/devices", different, "device-create-0001")
	if conflict.Code != http.StatusConflict || !strings.Contains(conflict.Body.String(), "idempotency_key_reused") {
		t.Fatalf("reuse status=%d body=%s", conflict.Code, conflict.Body.String())
	}
}

func TestStrictJSONAndDomainErrors(t *testing.T) {
	router := testRouter(t)
	unknownField := []byte(`{"id":"gateway-01","name":"Gateway","labels":{},"unexpected":true}`)
	response := performRequest(router, http.MethodPost, "/api/devices", unknownField, "")
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "invalid_json") {
		t.Fatalf("unknown field status=%d body=%s", response.Code, response.Body.String())
	}
	invalidID := []byte(`{"id":"INVALID ID","name":"Gateway","labels":{}}`)
	response = performRequest(router, http.MethodPost, "/api/devices", invalidID, "")
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "invalid_identifier") {
		t.Fatalf("invalid ID status=%d body=%s", response.Code, response.Body.String())
	}
}

func performRequest(handler http.Handler, method, path string, body []byte, key string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
