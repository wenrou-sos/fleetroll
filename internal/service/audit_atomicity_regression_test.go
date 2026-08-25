package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"fleetroll/internal/clock"
	"fleetroll/internal/domain"
	"fleetroll/internal/store"

	_ "modernc.org/sqlite"
)

func TestAuditFailureRollsBackMutations(t *testing.T) {
	t.Run("device registration", func(t *testing.T) {
		database, wallClock := openAuditFailureStore(t)
		service := NewDeviceService(Dependencies{Repository: database, Transactor: database}, wallClock)

		_, err := service.Register(context.Background(), RegisterDeviceInput{
			ID: "audit-device", Name: "Audit device", Labels: map[string]string{"site": "lab"}, Actor: "operator",
		})
		if err == nil {
			t.Fatal("device registration succeeded while its audit event was rejected")
		}
		if _, err := database.GetDevice(context.Background(), "audit-device"); !domain.IsNotFound(err) {
			t.Fatalf("device mutation was not rolled back: %v", err)
		}
	})

	t.Run("configuration creation", func(t *testing.T) {
		database, wallClock := openAuditFailureStore(t)
		service := NewConfigurationService(Dependencies{Repository: database, Transactor: database}, wallClock, 4096)

		_, err := service.Create(context.Background(), CreateConfigurationInput{
			Channel: "stable", Description: "Audit failure", Document: json.RawMessage(`{"enabled":true}`), Actor: "operator",
		})
		if err == nil {
			t.Fatal("configuration creation succeeded while its audit event was rejected")
		}
		configurations, err := database.ListConfigurations(context.Background(), store.ConfigurationFilter{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(configurations) != 0 {
			t.Fatalf("configuration mutation was not rolled back: %#v", configurations)
		}
	})
}

func openAuditFailureStore(t *testing.T) (*store.Store, *clock.Fake) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "audit-failure.db")
	database, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})

	control, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := control.Exec(`
CREATE TRIGGER reject_audit_insert
BEFORE INSERT ON audit_events
BEGIN
    SELECT RAISE(ABORT, 'audit sink unavailable');
END`); err != nil {
		_ = control.Close()
		t.Fatal(err)
	}
	if err := control.Close(); err != nil {
		t.Fatal(err)
	}

	return database, clock.NewFake(time.Date(2026, 8, 25, 9, 0, 0, 0, time.UTC))
}
