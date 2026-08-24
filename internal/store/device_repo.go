package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"fleetroll/internal/domain"
)

type DeviceFilter struct {
	Status domain.DeviceStatus
	Limit  int
	Offset int
}

func (s *Store) CreateDevice(ctx context.Context, device domain.Device) error {
	labels, err := json.Marshal(device.Labels)
	if err != nil {
		return domain.Internal("encode device labels", err)
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO devices(id, name, labels_json, status, last_sequence, reported_revision,
    health, health_message, last_seen_at, created_at, updated_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		device.ID, device.Name, string(labels), device.Status, device.LastSequence,
		device.ReportedRevision, device.Health, device.HealthMessage, nullableTime(device.LastSeenAt),
		encodeTime(device.CreatedAt), encodeTime(device.UpdatedAt),
	)
	return translateConstraint(err, "device_exists", "a device with this ID already exists")
}

func (s *Store) GetDevice(ctx context.Context, id string) (domain.Device, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT id, name, labels_json, status, last_sequence, reported_revision, health,
       health_message, last_seen_at, created_at, updated_at
FROM devices WHERE id = ?`, id)
	device, err := scanDevice(row)
	if err == sql.ErrNoRows {
		return domain.Device{}, domain.NotFound("device", id)
	}
	if err != nil {
		return domain.Device{}, domain.Internal("load device", err)
	}
	return device, nil
}

func (s *Store) ListDevices(ctx context.Context, filter DeviceFilter) ([]domain.Device, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query := `
SELECT id, name, labels_json, status, last_sequence, reported_revision, health,
       health_message, last_seen_at, created_at, updated_at
FROM devices`
	args := make([]any, 0, 3)
	if filter.Status != "" {
		query += " WHERE status = ?"
		args = append(args, filter.Status)
	}
	query += " ORDER BY id LIMIT ? OFFSET ?"
	args = append(args, limit, max(filter.Offset, 0))
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, domain.Internal("list devices", err)
	}
	defer rows.Close()
	devices := make([]domain.Device, 0)
	for rows.Next() {
		device, err := scanDevice(rows)
		if err != nil {
			return nil, domain.Internal("scan device", err)
		}
		devices = append(devices, device)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal("iterate devices", err)
	}
	return devices, nil
}

func (s *Store) UpdateDevice(ctx context.Context, device domain.Device) error {
	labels, err := json.Marshal(device.Labels)
	if err != nil {
		return domain.Internal("encode device labels", err)
	}
	result, err := s.db.ExecContext(ctx, `
UPDATE devices SET name = ?, labels_json = ?, status = ?, last_sequence = ?,
    reported_revision = ?, health = ?, health_message = ?, last_seen_at = ?, updated_at = ?
WHERE id = ?`,
		device.Name, string(labels), device.Status, device.LastSequence, device.ReportedRevision,
		device.Health, device.HealthMessage, nullableTime(device.LastSeenAt), encodeTime(device.UpdatedAt), device.ID,
	)
	if err != nil {
		return domain.Internal("update device", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return domain.Internal("inspect device update", err)
	}
	if count == 0 {
		return domain.NotFound("device", device.ID)
	}
	return nil
}

type scanner interface {
	Scan(...any) error
}

func scanDevice(row scanner) (domain.Device, error) {
	var device domain.Device
	var labels string
	var lastSeen sql.NullString
	var createdAt, updatedAt string
	if err := row.Scan(
		&device.ID, &device.Name, &labels, &device.Status, &device.LastSequence,
		&device.ReportedRevision, &device.Health, &device.HealthMessage, &lastSeen,
		&createdAt, &updatedAt,
	); err != nil {
		return domain.Device{}, err
	}
	if err := json.Unmarshal([]byte(labels), &device.Labels); err != nil {
		return domain.Device{}, fmt.Errorf("decode labels: %w", err)
	}
	var err error
	if device.CreatedAt, err = parseTime(createdAt); err != nil {
		return domain.Device{}, err
	}
	if device.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return domain.Device{}, err
	}
	if device.LastSeenAt, err = parseNullableTime(lastSeen); err != nil {
		return domain.Device{}, err
	}
	return device, nil
}

func (s *Store) SynchronizeAssignmentsForDevice(ctx context.Context, device domain.Device, now time.Time) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, target_revision, previous_revision, state
FROM rollout_assignments
WHERE device_id = ? AND state IN ('pending', 'applied', 'rollback')`, device.ID)
	if err != nil {
		return domain.Internal("load device assignments", err)
	}
	type update struct {
		id       string
		state    domain.AssignmentState
		reported bool
	}
	updates := make([]update, 0)
	for rows.Next() {
		var id, target, previous string
		var state domain.AssignmentState
		if err := rows.Scan(&id, &target, &previous, &state); err != nil {
			rows.Close()
			return domain.Internal("scan device assignment", err)
		}
		next := state
		reported := false
		if state == domain.AssignmentRollback {
			reported = previous != "" && device.ReportedRevision == previous
			if reported {
				next = domain.AssignmentRestored
			}
		} else {
			reported = device.ReportedRevision == target
			if reported {
				next = domain.AssignmentApplied
			}
		}
		updates = append(updates, update{id: id, state: next, reported: reported})
	}
	if err := rows.Close(); err != nil {
		return domain.Internal("close device assignment rows", err)
	}
	for _, item := range updates {
		_, err := s.db.ExecContext(ctx, `
UPDATE rollout_assignments
SET state = ?, reported_target = ?, observed_health = ?, updated_at = ?
WHERE id = ?`, item.state, item.reported, device.Health, encodeTime(now), item.id)
		if err != nil {
			return domain.Internal("synchronize device assignment", err)
		}
	}
	return nil
}

func (s *Store) ListDrift(ctx context.Context, now time.Time, offlineAfter time.Duration) ([]domain.DriftRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT d.id, d.name, a.rollout_id,
       CASE WHEN a.state = 'rollback' THEN a.previous_revision ELSE a.target_revision END,
       d.reported_revision, d.health, a.assigned_at, d.last_seen_at,
       json_extract(r.policy_json, '$.drift_grace_period')
FROM rollout_assignments a
JOIN devices d ON d.id = a.device_id
JOIN rollouts r ON r.id = a.rollout_id
WHERE a.state IN ('pending', 'applied', 'rollback')
ORDER BY a.assigned_at, d.id`)
	if err != nil {
		return nil, domain.Internal("query drift", err)
	}
	defer rows.Close()
	records := make([]domain.DriftRecord, 0)
	for rows.Next() {
		var record domain.DriftRecord
		var assigned string
		var lastSeen sql.NullString
		var graceNanos int64
		if err := rows.Scan(&record.DeviceID, &record.DeviceName, &record.RolloutID,
			&record.DesiredRevision, &record.ReportedRevision, &record.Health, &assigned,
			&lastSeen, &graceNanos); err != nil {
			return nil, domain.Internal("scan drift record", err)
		}
		var err error
		if record.AssignedAt, err = parseTime(assigned); err != nil {
			return nil, domain.Internal("parse drift assignment time", err)
		}
		record.DriftAge = max(now.Sub(record.AssignedAt), 0)
		record.WithinGrace = record.DriftAge < time.Duration(graceNanos)
		if lastSeen.Valid {
			seen, parseErr := parseTime(lastSeen.String)
			if parseErr != nil {
				return nil, domain.Internal("parse drift last seen time", parseErr)
			}
			record.Offline = now.Sub(seen) > offlineAfter
		} else {
			record.Offline = true
		}
		if record.ReportedRevision != record.DesiredRevision {
			records = append(records, record)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal("iterate drift records", err)
	}
	return records, nil
}

func normalizeSearch(value string) string {
	return "%" + strings.ToLower(strings.TrimSpace(value)) + "%"
}
