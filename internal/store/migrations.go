package store

import (
	"context"
	"database/sql"
	"fmt"
)

type migration struct {
	version int
	name    string
	sql     string
}

var migrations = []migration{
	{
		version: 1,
		name:    "initial control plane schema",
		sql: `
CREATE TABLE devices (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    labels_json TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('active', 'retired')),
    last_sequence INTEGER NOT NULL DEFAULT 0,
    reported_revision TEXT NOT NULL DEFAULT '',
    health TEXT NOT NULL CHECK (health IN ('unknown', 'healthy', 'degraded', 'unhealthy')),
    health_message TEXT NOT NULL DEFAULT '',
    last_seen_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX devices_status_idx ON devices(status);

CREATE TABLE configurations (
    id TEXT PRIMARY KEY,
    channel TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK (revision > 0),
    description TEXT NOT NULL,
    document_json TEXT NOT NULL,
    digest TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('draft', 'published')),
    author TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    published_at TEXT,
    UNIQUE(channel, revision)
);
CREATE INDEX configurations_channel_idx ON configurations(channel, revision DESC);

CREATE TABLE rollouts (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    configuration_id TEXT NOT NULL REFERENCES configurations(id),
    selector_json TEXT NOT NULL,
    wave_percentages_json TEXT NOT NULL,
    policy_json TEXT NOT NULL,
    state TEXT NOT NULL,
    current_wave INTEGER NOT NULL DEFAULT -1,
    pause_reason TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    scheduled_at TEXT,
    started_at TEXT,
    completed_at TEXT
);
CREATE INDEX rollouts_state_idx ON rollouts(state, updated_at);

CREATE TABLE rollout_waves (
    id TEXT PRIMARY KEY,
    rollout_id TEXT NOT NULL REFERENCES rollouts(id) ON DELETE CASCADE,
    wave_index INTEGER NOT NULL CHECK (wave_index >= 0),
    percentage INTEGER NOT NULL CHECK (percentage > 0 AND percentage <= 100),
    state TEXT NOT NULL CHECK (state IN ('pending', 'active', 'completed', 'paused')),
    device_count INTEGER NOT NULL CHECK (device_count >= 0),
    started_at TEXT,
    completed_at TEXT,
    UNIQUE(rollout_id, wave_index)
);

CREATE TABLE rollout_assignments (
    id TEXT PRIMARY KEY,
    rollout_id TEXT NOT NULL REFERENCES rollouts(id) ON DELETE CASCADE,
    wave_index INTEGER NOT NULL,
    device_id TEXT NOT NULL REFERENCES devices(id),
    target_revision TEXT NOT NULL,
    previous_revision TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL CHECK (state IN ('queued', 'pending', 'applied', 'rollback', 'restored', 'skipped')),
    assigned_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    reported_target INTEGER NOT NULL DEFAULT 0,
    observed_health TEXT NOT NULL DEFAULT 'unknown',
    UNIQUE(rollout_id, device_id),
    FOREIGN KEY(rollout_id, wave_index) REFERENCES rollout_waves(rollout_id, wave_index)
);
CREATE INDEX assignments_device_idx ON rollout_assignments(device_id, state);
CREATE INDEX assignments_wave_idx ON rollout_assignments(rollout_id, wave_index);

CREATE TABLE audit_events (
    id TEXT PRIMARY KEY,
    category TEXT NOT NULL,
    subject_id TEXT NOT NULL,
    action TEXT NOT NULL,
    actor TEXT NOT NULL,
    details_json TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX audit_events_time_idx ON audit_events(created_at DESC);
CREATE INDEX audit_events_subject_idx ON audit_events(category, subject_id, created_at DESC);

CREATE TABLE idempotency_records (
    scope TEXT NOT NULL,
    key TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    status_code INTEGER NOT NULL,
    response_body BLOB NOT NULL,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    PRIMARY KEY(scope, key)
);
CREATE INDEX idempotency_expiry_idx ON idempotency_records(expires_at);
`,
	},
}

func migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	for _, item := range migrations {
		var exists int
		err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM schema_migrations WHERE version = ?", item.version).Scan(&exists)
		if err != nil {
			return fmt.Errorf("check migration %d: %w", item.version, err)
		}
		if exists > 0 {
			continue
		}
		tx, err := db.BeginTx(ctx, &sql.TxOptions{})
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", item.version, err)
		}
		if _, err = tx.ExecContext(ctx, item.sql); err == nil {
			_, err = tx.ExecContext(ctx, "INSERT INTO schema_migrations(version, name) VALUES(?, ?)", item.version, item.name)
		}
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %d (%s): %w", item.version, item.name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", item.version, err)
		}
	}
	return nil
}
