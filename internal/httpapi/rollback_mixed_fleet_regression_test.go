package httpapi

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
	"fleetroll/internal/domain"
	"fleetroll/internal/service"
	"fleetroll/internal/store"
)

func TestMixedFleetRollbackRestoresOnlyDevicesWithPriorRevision(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "rollback.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})

	now := time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
	wallClock := clock.NewFake(now)
	deps := service.Dependencies{Repository: database, Transactor: database}
	services := Services{
		Devices:        service.NewDeviceService(deps, wallClock),
		Configurations: service.NewConfigurationService(deps, wallClock, 4096),
		Rollouts:       service.NewRolloutService(deps, wallClock),
		Queries:        service.NewQueryService(database, wallClock, time.Minute),
	}
	router := NewRouter(services, Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Repository: database,
		Clock: wallClock, RequestTimeout: 5 * time.Second, MaxBodyBytes: 64 * 1024,
	})
	reconciler := service.NewReconciler(
		deps,
		wallClock,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		time.Second,
	)

	request := func(method, path, body string, wantStatus int) []byte {
		t.Helper()
		httpRequest := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		httpRequest.Header.Set("Content-Type", "application/json")
		httpRequest.Header.Set("X-Actor", "rollback-test")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httpRequest)
		if response.Code != wantStatus {
			t.Fatalf("%s %s status=%d want=%d body=%s", method, path, response.Code, wantStatus, response.Body.String())
		}
		return append([]byte(nil), response.Body.Bytes()...)
	}
	createConfiguration := func(description, document string) string {
		t.Helper()
		body := request(http.MethodPost, "/api/configs",
			`{"channel":"stable","description":"`+description+`","document":`+document+`}`,
			http.StatusCreated,
		)
		var response struct {
			Data domain.Configuration `json:"data"`
		}
		if err := json.Unmarshal(body, &response); err != nil {
			t.Fatalf("decode configuration: %v", err)
		}
		request(http.MethodPost, "/api/configs/"+response.Data.ID+"/publish", "", http.StatusOK)
		return response.Data.ID
	}

	request(http.MethodPost, "/api/devices",
		`{"id":"gateway-prior","name":"Gateway with prior revision","labels":{"site":"lab"}}`,
		http.StatusCreated,
	)
	request(http.MethodPost, "/api/devices",
		`{"id":"gateway-fresh","name":"Newly managed gateway","labels":{"site":"lab"}}`,
		http.StatusCreated,
	)
	request(http.MethodPost, "/api/devices/gateway-prior/reports",
		`{"sequence":1,"reported_revision":"stable@1","health":"healthy"}`,
		http.StatusOK,
	)

	createConfiguration("previous", `{"mode":"previous"}`)
	targetConfigurationID := createConfiguration("target", `{"mode":"target"}`)
	rolloutBody := request(http.MethodPost, "/api/rollouts",
		`{"name":"Mixed fleet rollout","configuration_id":"`+targetConfigurationID+`",`+
			`"selector":{"site":"lab"},"wave_percentages":[100],`+
			`"policy":{"minimum_healthy_percent":100,"minimum_report_percent":100,`+
			`"observation_window":"1s","wave_timeout":"1m","drift_grace_period":"1m"}}`,
		http.StatusCreated,
	)
	var rolloutResponse struct {
		Data domain.Rollout `json:"data"`
	}
	if err := json.Unmarshal(rolloutBody, &rolloutResponse); err != nil {
		t.Fatalf("decode rollout: %v", err)
	}
	rolloutID := rolloutResponse.Data.ID
	request(http.MethodPost, "/api/rollouts/"+rolloutID+"/start", "", http.StatusOK)

	request(http.MethodPost, "/api/devices/gateway-prior/reports",
		`{"sequence":2,"reported_revision":"stable@2","health":"healthy"}`,
		http.StatusOK,
	)
	request(http.MethodPost, "/api/devices/gateway-fresh/reports",
		`{"sequence":1,"reported_revision":"stable@2","health":"healthy"}`,
		http.StatusOK,
	)
	wallClock.Advance(2 * time.Second)
	if err := reconciler.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}

	request(http.MethodPost, "/api/rollouts/"+rolloutID+"/rollback", "", http.StatusOK)
	request(http.MethodPost, "/api/devices/gateway-prior/reports",
		`{"sequence":3,"reported_revision":"stable@1","health":"healthy"}`,
		http.StatusOK,
	)
	if err := reconciler.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}

	detailBody := request(http.MethodGet, "/api/rollouts/"+rolloutID, "", http.StatusOK)
	var detailResponse struct {
		Data service.RolloutDetail `json:"data"`
	}
	if err := json.Unmarshal(detailBody, &detailResponse); err != nil {
		t.Fatalf("decode rollout detail: %v", err)
	}
	detail := detailResponse.Data
	if detail.Rollout.State != domain.RolloutRolledBack {
		t.Fatalf("rollout state=%q want=%q; assignments=%#v", detail.Rollout.State, domain.RolloutRolledBack, detail.Assignments)
	}
	states := make(map[string]domain.AssignmentState, len(detail.Assignments))
	for _, assignment := range detail.Assignments {
		states[assignment.DeviceID] = assignment.State
	}
	if states["gateway-prior"] != domain.AssignmentRestored {
		t.Errorf("gateway with prior revision state=%q want=%q", states["gateway-prior"], domain.AssignmentRestored)
	}
	if states["gateway-fresh"] != domain.AssignmentSkipped {
		t.Errorf("gateway without prior revision state=%q want=%q", states["gateway-fresh"], domain.AssignmentSkipped)
	}
}
