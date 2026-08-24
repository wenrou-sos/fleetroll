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

func TestSmallFleetPreservesConfiguredCanaryWave(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "canary-wave.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})

	now := time.Date(2026, 8, 23, 17, 30, 0, 0, time.UTC)
	wallClock := clock.NewFake(now)
	dependencies := service.Dependencies{Repository: database, Transactor: database}
	router := httpapi.NewRouter(httpapi.Services{
		Devices:        service.NewDeviceService(dependencies, wallClock),
		Configurations: service.NewConfigurationService(dependencies, wallClock, 4096),
		Rollouts:       service.NewRolloutService(dependencies, wallClock),
		Queries:        service.NewQueryService(database, wallClock, time.Minute),
	}, httpapi.Options{
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		Repository:     database,
		Clock:          wallClock,
		RequestTimeout: 5 * time.Second,
		MaxBodyBytes:   64 * 1024,
	})

	for _, id := range []string{"canary-device-01", "canary-device-02"} {
		response := requestBug2JSON(t, router, http.MethodPost, "/api/devices", map[string]any{
			"id": id, "name": id, "labels": map[string]string{"site": "canary-lab"},
		})
		if response.Code != http.StatusCreated {
			t.Fatalf("create device %s status=%d body=%s", id, response.Code, response.Body.String())
		}
	}

	draft := requestBug2JSON(t, router, http.MethodPost, "/api/configs", map[string]any{
		"channel": "stable", "description": "Canary target", "document": map[string]any{"mode": "safe"},
	})
	if draft.Code != http.StatusCreated {
		t.Fatalf("create configuration status=%d body=%s", draft.Code, draft.Body.String())
	}
	configurationID := responseBug2ID(t, draft.Body.Bytes())
	published := requestBug2JSON(t, router, http.MethodPost, "/api/configs/"+configurationID+"/publish", map[string]any{})
	if published.Code != http.StatusOK {
		t.Fatalf("publish configuration status=%d body=%s", published.Code, published.Body.String())
	}

	created := requestBug2JSON(t, router, http.MethodPost, "/api/rollouts", map[string]any{
		"name":             "Two-device canary",
		"configuration_id": configurationID,
		"selector":         map[string]string{"site": "canary-lab"},
		"wave_percentages": []int{10, 90},
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create rollout status=%d body=%s", created.Code, created.Body.String())
	}
	rolloutID := responseBug2ID(t, created.Body.Bytes())
	started := requestBug2JSON(t, router, http.MethodPost, "/api/rollouts/"+rolloutID+"/start", map[string]any{})
	if started.Code != http.StatusOK {
		t.Fatalf("start rollout status=%d body=%s", started.Code, started.Body.String())
	}

	var payload struct {
		Data struct {
			Waves []struct {
				Index       int    `json:"index"`
				Percentage  int    `json:"percentage"`
				State       string `json:"state"`
				DeviceCount int    `json:"device_count"`
			} `json:"waves"`
			Assignments []struct {
				DeviceID  string `json:"device_id"`
				WaveIndex int    `json:"wave_index"`
				State     string `json:"state"`
			} `json:"assignments"`
		} `json:"data"`
	}
	if err := json.Unmarshal(started.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode start response: %v", err)
	}
	if len(payload.Data.Waves) != 2 {
		t.Fatalf("wave count=%d want=2 body=%s", len(payload.Data.Waves), started.Body.String())
	}
	if payload.Data.Waves[0].DeviceCount != 1 || payload.Data.Waves[0].State != "active" ||
		payload.Data.Waves[1].DeviceCount != 1 || payload.Data.Waves[1].State != "pending" {
		t.Fatalf("unexpected two-device wave plan: %#v", payload.Data.Waves)
	}
	pending, queued := 0, 0
	for _, assignment := range payload.Data.Assignments {
		switch assignment.State {
		case "pending":
			pending++
		case "queued":
			queued++
		}
	}
	if pending != 1 || queued != 1 {
		t.Fatalf("assignment states pending=%d queued=%d body=%s", pending, queued, started.Body.String())
	}
}

func requestBug2JSON(t *testing.T, handler http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(method, path, bytes.NewReader(encoded))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func responseBug2ID(t *testing.T, body []byte) string {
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
