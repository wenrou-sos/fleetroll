package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"fleetroll/internal/domain"
)

type RolloutFilter struct {
	States []domain.RolloutState
	Limit  int
	Offset int
}

func (s *Store) CreateRollout(ctx context.Context, rollout domain.Rollout) error {
	selector, percentages, policy, err := encodeRolloutValues(rollout)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO rollouts(id, name, configuration_id, selector_json, wave_percentages_json,
    policy_json, state, current_wave, pause_reason, created_by, created_at, updated_at,
    scheduled_at, started_at, completed_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rollout.ID, rollout.Name, rollout.ConfigurationID, selector, percentages, policy,
		rollout.State, rollout.CurrentWave, rollout.PauseReason, rollout.CreatedBy,
		encodeTime(rollout.CreatedAt), encodeTime(rollout.UpdatedAt), nullableTime(rollout.ScheduledAt),
		nullableTime(rollout.StartedAt), nullableTime(rollout.CompletedAt),
	)
	return translateConstraint(err, "rollout_exists", "rollout already exists")
}

func (s *Store) GetRollout(ctx context.Context, id string) (domain.Rollout, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT id, name, configuration_id, selector_json, wave_percentages_json, policy_json,
       state, current_wave, pause_reason, created_by, created_at, updated_at,
       scheduled_at, started_at, completed_at
FROM rollouts WHERE id = ?`, id)
	rollout, err := scanRollout(row)
	if err == sql.ErrNoRows {
		return domain.Rollout{}, domain.NotFound("rollout", id)
	}
	if err != nil {
		return domain.Rollout{}, domain.Internal("load rollout", err)
	}
	return rollout, nil
}

func (s *Store) ListRollouts(ctx context.Context, filter RolloutFilter) ([]domain.Rollout, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	query := `
SELECT id, name, configuration_id, selector_json, wave_percentages_json, policy_json,
       state, current_wave, pause_reason, created_by, created_at, updated_at,
       scheduled_at, started_at, completed_at
FROM rollouts`
	args := make([]any, 0, len(filter.States)+2)
	if len(filter.States) > 0 {
		marks := make([]string, len(filter.States))
		for index, state := range filter.States {
			marks[index] = "?"
			args = append(args, state)
		}
		query += " WHERE state IN (" + strings.Join(marks, ",") + ")"
	}
	query += " ORDER BY created_at DESC LIMIT ? OFFSET ?"
	args = append(args, limit, max(filter.Offset, 0))
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, domain.Internal("list rollouts", err)
	}
	defer rows.Close()
	items := make([]domain.Rollout, 0)
	for rows.Next() {
		rollout, err := scanRollout(rows)
		if err != nil {
			return nil, domain.Internal("scan rollout", err)
		}
		items = append(items, rollout)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal("iterate rollouts", err)
	}
	return items, nil
}

func (s *Store) UpdateRollout(ctx context.Context, rollout domain.Rollout) error {
	selector, percentages, policy, err := encodeRolloutValues(rollout)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `
UPDATE rollouts SET name = ?, configuration_id = ?, selector_json = ?,
    wave_percentages_json = ?, policy_json = ?, state = ?, current_wave = ?,
    pause_reason = ?, updated_at = ?, scheduled_at = ?, started_at = ?, completed_at = ?
WHERE id = ?`,
		rollout.Name, rollout.ConfigurationID, selector, percentages, policy, rollout.State,
		rollout.CurrentWave, rollout.PauseReason, encodeTime(rollout.UpdatedAt),
		nullableTime(rollout.ScheduledAt), nullableTime(rollout.StartedAt),
		nullableTime(rollout.CompletedAt), rollout.ID,
	)
	if err != nil {
		return domain.Internal("update rollout", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return domain.Internal("inspect rollout update", err)
	}
	if count == 0 {
		return domain.NotFound("rollout", rollout.ID)
	}
	return nil
}

func encodeRolloutValues(rollout domain.Rollout) (string, string, string, error) {
	selector, err := json.Marshal(rollout.Selector)
	if err != nil {
		return "", "", "", domain.Internal("encode rollout selector", err)
	}
	percentages, err := json.Marshal(rollout.WavePercentages)
	if err != nil {
		return "", "", "", domain.Internal("encode rollout wave plan", err)
	}
	policy, err := json.Marshal(rollout.Policy)
	if err != nil {
		return "", "", "", domain.Internal("encode rollout policy", err)
	}
	return string(selector), string(percentages), string(policy), nil
}

func scanRollout(row scanner) (domain.Rollout, error) {
	var rollout domain.Rollout
	var selector, percentages, policy string
	var createdAt, updatedAt string
	var scheduledAt, startedAt, completedAt sql.NullString
	if err := row.Scan(&rollout.ID, &rollout.Name, &rollout.ConfigurationID, &selector,
		&percentages, &policy, &rollout.State, &rollout.CurrentWave, &rollout.PauseReason,
		&rollout.CreatedBy, &createdAt, &updatedAt, &scheduledAt, &startedAt, &completedAt); err != nil {
		return domain.Rollout{}, err
	}
	if err := json.Unmarshal([]byte(selector), &rollout.Selector); err != nil {
		return domain.Rollout{}, err
	}
	if err := json.Unmarshal([]byte(percentages), &rollout.WavePercentages); err != nil {
		return domain.Rollout{}, err
	}
	if err := json.Unmarshal([]byte(policy), &rollout.Policy); err != nil {
		return domain.Rollout{}, err
	}
	var err error
	if rollout.CreatedAt, err = parseTime(createdAt); err != nil {
		return domain.Rollout{}, err
	}
	if rollout.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return domain.Rollout{}, err
	}
	if rollout.ScheduledAt, err = parseNullableTime(scheduledAt); err != nil {
		return domain.Rollout{}, err
	}
	if rollout.StartedAt, err = parseNullableTime(startedAt); err != nil {
		return domain.Rollout{}, err
	}
	if rollout.CompletedAt, err = parseNullableTime(completedAt); err != nil {
		return domain.Rollout{}, err
	}
	return rollout, nil
}

func (s *Store) ReplaceWaves(ctx context.Context, rolloutID string, waves []domain.Wave) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM rollout_waves WHERE rollout_id = ?", rolloutID); err != nil {
		return domain.Internal("clear rollout waves", err)
	}
	for _, wave := range waves {
		_, err := s.db.ExecContext(ctx, `
INSERT INTO rollout_waves(id, rollout_id, wave_index, percentage, state, device_count,
    started_at, completed_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
			wave.ID, wave.RolloutID, wave.Index, wave.Percentage, wave.State, wave.DeviceCount,
			nullableTime(wave.StartedAt), nullableTime(wave.CompletedAt),
		)
		if err != nil {
			return translateConstraint(err, "invalid_rollout_wave", "rollout wave could not be stored")
		}
	}
	return nil
}

func (s *Store) ListWaves(ctx context.Context, rolloutID string) ([]domain.Wave, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, rollout_id, wave_index, percentage, state, device_count, started_at, completed_at
FROM rollout_waves WHERE rollout_id = ? ORDER BY wave_index`, rolloutID)
	if err != nil {
		return nil, domain.Internal("list rollout waves", err)
	}
	defer rows.Close()
	waves := make([]domain.Wave, 0)
	for rows.Next() {
		wave, err := scanWave(rows)
		if err != nil {
			return nil, domain.Internal("scan rollout wave", err)
		}
		waves = append(waves, wave)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal("iterate rollout waves", err)
	}
	return waves, nil
}

func (s *Store) UpdateWave(ctx context.Context, wave domain.Wave) error {
	result, err := s.db.ExecContext(ctx, `
UPDATE rollout_waves SET state = ?, device_count = ?, started_at = ?, completed_at = ?
WHERE id = ? AND rollout_id = ?`, wave.State, wave.DeviceCount, nullableTime(wave.StartedAt),
		nullableTime(wave.CompletedAt), wave.ID, wave.RolloutID)
	if err != nil {
		return domain.Internal("update rollout wave", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return domain.Internal("inspect wave update", err)
	}
	if count == 0 {
		return domain.NotFound("wave", wave.ID)
	}
	return nil
}

func scanWave(row scanner) (domain.Wave, error) {
	var wave domain.Wave
	var startedAt, completedAt sql.NullString
	if err := row.Scan(&wave.ID, &wave.RolloutID, &wave.Index, &wave.Percentage,
		&wave.State, &wave.DeviceCount, &startedAt, &completedAt); err != nil {
		return domain.Wave{}, err
	}
	var err error
	if wave.StartedAt, err = parseNullableTime(startedAt); err != nil {
		return domain.Wave{}, err
	}
	if wave.CompletedAt, err = parseNullableTime(completedAt); err != nil {
		return domain.Wave{}, err
	}
	return wave, nil
}

func (s *Store) ReplaceAssignments(ctx context.Context, rolloutID string, assignments []domain.Assignment) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM rollout_assignments WHERE rollout_id = ?", rolloutID); err != nil {
		return domain.Internal("clear rollout assignments", err)
	}
	for _, assignment := range assignments {
		if err := s.insertAssignment(ctx, assignment); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) insertAssignment(ctx context.Context, assignment domain.Assignment) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO rollout_assignments(id, rollout_id, wave_index, device_id, target_revision,
    previous_revision, state, assigned_at, updated_at, reported_target, observed_health)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		assignment.ID, assignment.RolloutID, assignment.WaveIndex, assignment.DeviceID,
		assignment.TargetRevision, assignment.PreviousRevision, assignment.State,
		encodeTime(assignment.AssignedAt), encodeTime(assignment.UpdatedAt),
		assignment.ReportedTarget, assignment.ObservedHealth,
	)
	return translateConstraint(err, "invalid_assignment", "rollout assignment could not be stored")
}

func (s *Store) ListAssignments(ctx context.Context, rolloutID string, waveIndex *int) ([]domain.Assignment, error) {
	query := `
SELECT id, rollout_id, wave_index, device_id, target_revision, previous_revision,
       state, assigned_at, updated_at, reported_target, observed_health
FROM rollout_assignments WHERE rollout_id = ?`
	args := []any{rolloutID}
	if waveIndex != nil {
		query += " AND wave_index = ?"
		args = append(args, *waveIndex)
	}
	query += " ORDER BY wave_index, device_id"
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, domain.Internal("list rollout assignments", err)
	}
	defer rows.Close()
	items := make([]domain.Assignment, 0)
	for rows.Next() {
		assignment, err := scanAssignment(rows)
		if err != nil {
			return nil, domain.Internal("scan rollout assignment", err)
		}
		items = append(items, assignment)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal("iterate rollout assignments", err)
	}
	return items, nil
}

func (s *Store) UpdateAssignment(ctx context.Context, assignment domain.Assignment) error {
	result, err := s.db.ExecContext(ctx, `
UPDATE rollout_assignments SET target_revision = ?, previous_revision = ?, state = ?,
    updated_at = ?, reported_target = ?, observed_health = ? WHERE id = ?`,
		assignment.TargetRevision, assignment.PreviousRevision, assignment.State,
		encodeTime(assignment.UpdatedAt), assignment.ReportedTarget, assignment.ObservedHealth,
		assignment.ID,
	)
	if err != nil {
		return domain.Internal("update rollout assignment", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return domain.Internal("inspect assignment update", err)
	}
	if count == 0 {
		return domain.NotFound("assignment", assignment.ID)
	}
	return nil
}

func scanAssignment(row scanner) (domain.Assignment, error) {
	var assignment domain.Assignment
	var assignedAt, updatedAt string
	if err := row.Scan(&assignment.ID, &assignment.RolloutID, &assignment.WaveIndex,
		&assignment.DeviceID, &assignment.TargetRevision, &assignment.PreviousRevision,
		&assignment.State, &assignedAt, &updatedAt, &assignment.ReportedTarget,
		&assignment.ObservedHealth); err != nil {
		return domain.Assignment{}, err
	}
	var err error
	if assignment.AssignedAt, err = parseTime(assignedAt); err != nil {
		return domain.Assignment{}, err
	}
	if assignment.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return domain.Assignment{}, err
	}
	return assignment, nil
}
