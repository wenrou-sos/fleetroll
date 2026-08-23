package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"fleetroll/internal/clock"
	"fleetroll/internal/httpapi"
	"fleetroll/internal/service"
	"fleetroll/internal/store"
)

func TestCompletedRolloutReportsRegressedDeviceAsDrift(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "drift-regression.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})

	now := time.Date(2026, 8, 23, 16, 0, 0, 0, time.UTC)
	wallClock := clock.NewFake(now)
	dependencies := service.Dependencies{Repository: database, Transactor: database}
	deviceService := service.NewDeviceService(dependencies, wallClock)
	configurationService := service.NewConfigurationService(dependencies, wallClock, 4096)
	rolloutService := service.NewRolloutService(dependencies, wallClock)
	queryService := service.NewQueryService(database, wallClock, time.Minute)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	reconciler := service.NewReconciler(dependencies, wallClock, logger, time.Second)
	router := httpapi.NewRouter(httpapi.Services{
		Devices:        deviceService,
		Configurations: configurationService,
		Rollouts:       rolloutService,
		Queries:        queryService,
	}, httpapi.Options{
		Logger:         logger,
		Repository:     database,
		Clock:          wallClock,
		RequestTimeout: 5 * time.Second,
		MaxBodyBytes:   64 * 1024,
	})

	device := requestJSON(t, router, http.MethodPost, "/api/devices", map[string]any{
		"id":     "gateway-regression-01",
		"name":   "Regression gateway",
		"labels": map[string]string{"site": "regression-lab"},
	})
	if device.Status != http.StatusCreated {
		t.Fatalf("create device status=%d body=%s", device.Status, device.Body)
	}

	draft := requestJSON(t, router, http.MethodPost, "/api/configs", map[string]any{
		"channel":     "stable",
		"description": "Regression target",
		"document":    map[string]any{"telemetry_interval_seconds": 30},
	})
	if draft.Status != http.StatusCreated {
		t.Fatalf("create configuration status=%d body=%s", draft.Status, draft.Body)
	}
	configurationID := responseID(t, draft.Body)
	published := requestJSON(t, router, http.MethodPost, "/api/configs/"+configurationID+"/publish", map[string]any{})
	if published.Status != http.StatusOK {
		t.Fatalf("publish configuration status=%d body=%s", published.Status, published.Body)
	}

	rolloutResponse := requestJSON(t, router, http.MethodPost, "/api/rollouts", map[string]any{
		"name":             "Regression rollout",
		"configuration_id": configurationID,
		"selector":         map[string]string{"site": "regression-lab"},
		"wave_percentages": []int{100},
		"policy": map[string]any{
			"minimum_healthy_percent": 100,
			"minimum_report_percent":  100,
			"observation_window":      "1s",
			"wave_timeout":            "1m",
			"drift_grace_period":      "0s",
		},
	})
	if rolloutResponse.Status != http.StatusCreated {
		t.Fatalf("create rollout status=%d body=%s", rolloutResponse.Status, rolloutResponse.Body)
	}
	rolloutID := responseID(t, rolloutResponse.Body)
	started := requestJSON(t, router, http.MethodPost, "/api/rollouts/"+rolloutID+"/start", map[string]any{})
	if started.Status != http.StatusOK {
		t.Fatalf("start rollout status=%d body=%s", started.Status, started.Body)
	}

	applied := requestJSON(t, router, http.MethodPost, "/api/devices/gateway-regression-01/reports", map[string]any{
		"sequence":          1,
		"reported_revision": "stable@1",
		"health":            "healthy",
	})
	if applied.Status != http.StatusOK {
		t.Fatalf("report target status=%d body=%s", applied.Status, applied.Body)
	}
	wallClock.Advance(2 * time.Second)
	if err := reconciler.RunOnce(ctx); err != nil {
		t.Fatalf("complete rollout: %v", err)
	}

	regressed := requestJSON(t, router, http.MethodPost, "/api/devices/gateway-regression-01/reports", map[string]any{
		"sequence":          2,
		"reported_revision": "stable@0",
		"health":            "healthy",
	})
	if regressed.Status != http.StatusOK {
		t.Fatalf("report regressed revision status=%d body=%s", regressed.Status, regressed.Body)
	}

	drift := requestJSON(t, router, http.MethodGet, "/api/drift?include_grace=true", nil)
	if drift.Status != http.StatusOK {
		t.Fatalf("query drift status=%d body=%s", drift.Status, drift.Body)
	}
	var payload struct {
		Data []struct {
			DeviceID         string `json:"device_id"`
			DesiredRevision  string `json:"desired_revision"`
			ReportedRevision string `json:"reported_revision"`
		} `json:"data"`
	}
	if err := json.Unmarshal(drift.Body, &payload); err != nil {
		t.Fatalf("decode drift response: %v", err)
	}
	if len(payload.Data) != 1 {
		t.Fatalf("drift count=%d want=1 body=%s", len(payload.Data), drift.Body)
	}
	if payload.Data[0].DeviceID != "gateway-regression-01" ||
		payload.Data[0].DesiredRevision != "stable@1" ||
		payload.Data[0].ReportedRevision != "stable@0" {
		t.Fatalf("unexpected drift record: %#v", payload.Data[0])
	}
}

type testResponse struct {
	Status int
	Body   []byte
}

func requestJSON(t *testing.T, handler http.Handler, method, path string, body any) testResponse {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	request := httptest.NewRequest(method, path, reader)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return testResponse{Status: response.Code, Body: response.Body.Bytes()}
}

func responseID(t *testing.T, body []byte) string {
	t.Helper()
	var payload struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode resource response: %v", err)
	}
	if payload.Data.ID == "" {
		t.Fatalf("response has no resource ID: %s", body)
	}
	return payload.Data.ID
}
