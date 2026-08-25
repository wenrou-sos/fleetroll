package service

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"fleetroll/internal/clock"
	"fleetroll/internal/domain"
	"fleetroll/internal/store"
)

func TestCancelledContextDoesNotCommitMutations(t *testing.T) {
	setupCtx := context.Background()
	database, err := store.Open(setupCtx, filepath.Join(t.TempDir(), "cancelled-mutations.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	now := time.Date(2026, 8, 25, 3, 0, 0, 0, time.UTC)
	wallClock := clock.NewFake(now)
	deps := Dependencies{Repository: database, Transactor: database}
	devices := NewDeviceService(deps, wallClock)
	configurations := NewConfigurationService(deps, wallClock, 4096)

	if _, err := devices.Register(setupCtx, RegisterDeviceInput{
		ID: "gateway-cancelled", Name: "Cancelled gateway", Labels: map[string]string{"site": "lab"}, Actor: "test",
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err := configurations.Create(setupCtx, CreateConfigurationInput{
		Channel: "stable", Description: "before cancellation", Document: json.RawMessage(`{"mode":"safe"}`), Actor: "test",
	})
	if err != nil {
		t.Fatal(err)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := devices.Report(cancelled, "gateway-cancelled", ReportDeviceInput{
		Sequence: 1, ReportedRevision: "stable@1", Health: domain.HealthHealthy, Actor: "device",
	}); err == nil {
		t.Error("device report succeeded after its request context was cancelled")
	}
	storedDevice, err := devices.Get(setupCtx, "gateway-cancelled")
	if err != nil {
		t.Fatal(err)
	}
	if storedDevice.LastSequence != 0 || storedDevice.ReportedRevision != "" || storedDevice.Health != domain.HealthUnknown {
		t.Errorf("cancelled report mutated device: %#v", storedDevice)
	}
	if count := auditActionCount(t, database, "device", "gateway-cancelled", "reported"); count != 0 {
		t.Errorf("cancelled report wrote %d audit events", count)
	}

	if _, err := configurations.Update(cancelled, cfg.ID, UpdateConfigurationInput{
		Description: "after cancellation", Document: json.RawMessage(`{"mode":"unsafe"}`), Actor: "test",
	}); err == nil {
		t.Error("configuration update succeeded after its request context was cancelled")
	}
	storedConfiguration, err := configurations.Get(setupCtx, cfg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if storedConfiguration.Description != cfg.Description || storedConfiguration.Digest != cfg.Digest ||
		string(storedConfiguration.Document) != string(cfg.Document) {
		t.Errorf("cancelled update mutated configuration: %#v", storedConfiguration)
	}
	if count := auditActionCount(t, database, "configuration", cfg.ID, "draft_updated"); count != 0 {
		t.Errorf("cancelled configuration update wrote %d audit events", count)
	}

	reportResult, err := devices.Report(setupCtx, "gateway-cancelled", ReportDeviceInput{
		Sequence: 1, ReportedRevision: "stable@1", Health: domain.HealthHealthy, Actor: "device",
	})
	if err != nil || !reportResult.Applied {
		t.Fatalf("normal device report: applied=%v err=%v", reportResult.Applied, err)
	}
	if _, err := configurations.Update(setupCtx, cfg.ID, UpdateConfigurationInput{
		Description: "normal update", Document: json.RawMessage(`{"mode":"normal"}`), Actor: "test",
	}); err != nil {
		t.Fatalf("normal configuration update: %v", err)
	}
	if count := auditActionCount(t, database, "device", "gateway-cancelled", "reported"); count != 1 {
		t.Errorf("normal report audit count=%d, want 1", count)
	}
	if count := auditActionCount(t, database, "configuration", cfg.ID, "draft_updated"); count != 1 {
		t.Errorf("normal configuration update audit count=%d, want 1", count)
	}
}

func auditActionCount(t *testing.T, database *store.Store, category, subjectID, action string) int {
	t.Helper()
	events, err := database.ListAudit(context.Background(), store.AuditFilter{
		Category: category, SubjectID: subjectID, Limit: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range events {
		if event.Action == action {
			count++
		}
	}
	return count
}
