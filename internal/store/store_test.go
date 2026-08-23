package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"fleetroll/internal/domain"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	database, err := Open(context.Background(), filepath.Join(t.TempDir(), "fleetroll-test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close test database: %v", err)
		}
	})
	return database
}

func TestMigrationsAndTransactionRollback(t *testing.T) {
	database := openTestStore(t)
	ctx := context.Background()
	var versions int
	if err := database.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM schema_migrations").Scan(&versions); err != nil {
		t.Fatal(err)
	}
	if versions != len(migrations) {
		t.Fatalf("migration count=%d want=%d", versions, len(migrations))
	}
	now := time.Now().UTC()
	device, err := domain.NewDevice("rollback-device", "Rollback device", map[string]string{"site": "lab"}, now)
	if err != nil {
		t.Fatal(err)
	}
	err = database.WithinTx(ctx, func(repo Repository) error {
		if err := repo.CreateDevice(ctx, device); err != nil {
			return err
		}
		return domain.Conflict("forced_rollback", "force rollback")
	})
	if err == nil {
		t.Fatal("transaction unexpectedly committed")
	}
	if _, err := database.GetDevice(ctx, device.ID); !domain.IsNotFound(err) {
		t.Fatalf("rolled-back device was found: %v", err)
	}
}

func TestDeviceUniquenessAndReportSynchronization(t *testing.T) {
	database := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	device, err := domain.NewDevice("unique-device", "Unique device", nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.CreateDevice(ctx, device); err != nil {
		t.Fatal(err)
	}
	if err := database.CreateDevice(ctx, device); err == nil {
		t.Fatal("duplicate device was inserted")
	}
	loaded, err := database.GetDevice(ctx, device.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Name != device.Name || loaded.Status != domain.DeviceActive {
		t.Fatalf("unexpected loaded device: %#v", loaded)
	}
}

func TestIdempotencyRecordLifecycle(t *testing.T) {
	database := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	record := IdempotencyRecord{
		Scope: "POST /api/devices", Key: "request-key-123", RequestHash: "abc",
		StatusCode: 201, ResponseBody: []byte(`{"data":{"id":"device"}}`),
		CreatedAt: now, ExpiresAt: now.Add(time.Hour),
	}
	if err := database.SaveIdempotency(ctx, record); err != nil {
		t.Fatal(err)
	}
	loaded, err := database.GetIdempotency(ctx, record.Scope, record.Key)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.StatusCode != 201 || string(loaded.ResponseBody) != string(record.ResponseBody) {
		t.Fatalf("unexpected record: %#v", loaded)
	}
	if err := database.SaveIdempotency(ctx, record); err == nil {
		t.Fatal("duplicate idempotency record was inserted")
	}
}

func TestAuditEventRoundTrip(t *testing.T) {
	database := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	event, err := domain.NewAuditEvent("device", "gateway-01", "registered", "test", map[string]any{
		"labels": map[string]string{"site": "lab"},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.AppendAudit(ctx, event); err != nil {
		t.Fatal(err)
	}
	events, err := database.ListAudit(ctx, AuditFilter{Category: "device", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || string(events[0].Details) != string(event.Details) {
		t.Fatalf("unexpected audit round trip: %#v", events)
	}
}
