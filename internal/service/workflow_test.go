package service

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"fleetroll/internal/clock"
	"fleetroll/internal/domain"
	"fleetroll/internal/store"
)

func TestCompleteRolloutWorkflow(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "workflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	now := time.Date(2026, 8, 23, 14, 0, 0, 0, time.UTC)
	wallClock := clock.NewFake(now)
	deps := Dependencies{Repository: database, Transactor: database}
	devices := NewDeviceService(deps, wallClock)
	configurations := NewConfigurationService(deps, wallClock, 4096)
	rollouts := NewRolloutService(deps, wallClock)
	reconciler := NewReconciler(deps, wallClock, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Second)

	for _, id := range []string{"gateway-01", "gateway-02"} {
		if _, err := devices.Register(ctx, RegisterDeviceInput{
			ID: id, Name: id, Labels: map[string]string{"site": "shanghai"}, Actor: "test",
		}); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := configurations.Create(ctx, CreateConfigurationInput{
		Channel: "stable", Description: "Test revision", Document: json.RawMessage(`{"interval":30}`), Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err = configurations.Publish(ctx, cfg.ID, "test"); err != nil {
		t.Fatal(err)
	}
	rollout, err := rollouts.Create(ctx, CreateRolloutInput{
		Name: "Shanghai rollout", ConfigurationID: cfg.ID,
		Selector: map[string]string{"site": "shanghai"}, WavePercentages: []int{100},
		Policy: domain.HealthPolicy{
			MinimumHealthyPercent: 100, MinimumReportPercent: 100,
			ObservationWindow: time.Second, WaveTimeout: time.Minute, DriftGracePeriod: 0,
		}, Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := rollouts.Start(ctx, rollout.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Assignments) != 2 || detail.Rollout.State != domain.RolloutRunning {
		t.Fatalf("unexpected start detail: %#v", detail)
	}
	for _, id := range []string{"gateway-01", "gateway-02"} {
		result, err := devices.Report(ctx, id, ReportDeviceInput{
			Sequence: 1, ReportedRevision: "stable@1", Health: domain.HealthHealthy, Actor: "device",
		})
		if err != nil || !result.Applied {
			t.Fatalf("report %s: applied=%v err=%v", id, result.Applied, err)
		}
	}
	wallClock.Advance(2 * time.Second)
	if err := reconciler.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	completed, err := rollouts.Get(ctx, rollout.ID)
	if err != nil {
		t.Fatal(err)
	}
	if completed.Rollout.State != domain.RolloutCompleted || completed.Waves[0].State != domain.WaveCompleted {
		t.Fatalf("rollout did not complete: %#v", completed)
	}
}

func TestRolloutPausesWhenHealthPolicyFails(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "policy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	now := time.Date(2026, 8, 23, 15, 0, 0, 0, time.UTC)
	wallClock := clock.NewFake(now)
	deps := Dependencies{Repository: database, Transactor: database}
	devices := NewDeviceService(deps, wallClock)
	configurations := NewConfigurationService(deps, wallClock, 4096)
	rollouts := NewRolloutService(deps, wallClock)
	reconciler := NewReconciler(deps, wallClock, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Second)

	if _, err := devices.Register(ctx, RegisterDeviceInput{ID: "bad-device", Name: "Bad device", Labels: map[string]string{"ring": "canary"}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := configurations.Create(ctx, CreateConfigurationInput{Channel: "stable", Document: json.RawMessage(`{"enabled":true}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := configurations.Publish(ctx, cfg.ID, "test"); err != nil {
		t.Fatal(err)
	}
	rollout, err := rollouts.Create(ctx, CreateRolloutInput{
		Name: "Canary", ConfigurationID: cfg.ID, Selector: map[string]string{"ring": "canary"},
		WavePercentages: []int{100}, Policy: domain.HealthPolicy{
			MinimumHealthyPercent: 100, MinimumReportPercent: 100,
			ObservationWindow: time.Second, WaveTimeout: time.Minute, DriftGracePeriod: 0,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rollouts.Start(ctx, rollout.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := devices.Report(ctx, "bad-device", ReportDeviceInput{
		Sequence: 1, ReportedRevision: "stable@1", Health: domain.HealthUnhealthy,
	}); err != nil {
		t.Fatal(err)
	}
	wallClock.Advance(2 * time.Second)
	if err := reconciler.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	detail, err := rollouts.Get(ctx, rollout.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Rollout.State != domain.RolloutPaused || detail.Rollout.PauseReason == "" {
		t.Fatalf("rollout was not policy-paused: %#v", detail.Rollout)
	}
}
