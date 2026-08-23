package store

import (
	"context"
	"database/sql"
	"strings"

	"fleetroll/internal/domain"
)

type AuditFilter struct {
	Category  string
	SubjectID string
	Limit     int
	Offset    int
}

func (s *Store) AppendAudit(ctx context.Context, event domain.AuditEvent) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO audit_events(id, category, subject_id, action, actor, details_json, created_at)
VALUES(?, ?, ?, ?, ?, ?, ?)`, event.ID, event.Category, event.SubjectID, event.Action,
		event.Actor, string(event.Details), encodeTime(event.CreatedAt))
	return translateConstraint(err, "audit_event_exists", "audit event already exists")
}

func (s *Store) ListAudit(ctx context.Context, filter AuditFilter) ([]domain.AuditEvent, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	clauses := make([]string, 0, 2)
	args := make([]any, 0, 4)
	if strings.TrimSpace(filter.Category) != "" {
		clauses = append(clauses, "category = ?")
		args = append(args, strings.TrimSpace(filter.Category))
	}
	if strings.TrimSpace(filter.SubjectID) != "" {
		clauses = append(clauses, "subject_id = ?")
		args = append(args, strings.TrimSpace(filter.SubjectID))
	}
	query := "SELECT id, category, subject_id, action, actor, details_json, created_at FROM audit_events"
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += " ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?"
	args = append(args, limit, max(filter.Offset, 0))
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, domain.Internal("list audit events", err)
	}
	defer rows.Close()
	events := make([]domain.AuditEvent, 0)
	for rows.Next() {
		var event domain.AuditEvent
		var details string
		var createdAt string
		if err := rows.Scan(&event.ID, &event.Category, &event.SubjectID, &event.Action,
			&event.Actor, &details, &createdAt); err != nil {
			return nil, domain.Internal("scan audit event", err)
		}
		event.Details = []byte(details)
		if event.CreatedAt, err = parseTime(createdAt); err != nil {
			return nil, domain.Internal("parse audit event time", err)
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal("iterate audit events", err)
	}
	return events, nil
}

func countAudit(ctx context.Context, db dbtx) (int, error) {
	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_events").Scan(&count); err != nil {
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return 0, err
	}
	return count, nil
}
