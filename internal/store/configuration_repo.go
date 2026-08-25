package store

import (
	"context"
	"database/sql"
	"strings"

	"fleetroll/internal/domain"
)

type ConfigurationFilter struct {
	Channel string
	State   domain.ConfigurationState
	Limit   int
	Offset  int
}

func (s *Store) NextConfigurationRevision(ctx context.Context, channel string) (int, error) {
	var revision int
	err := s.db.QueryRowContext(ctx,
		"SELECT COALESCE(MAX(revision), 0) + 1 FROM configurations WHERE channel = ?",
		channel,
	).Scan(&revision)
	if err != nil {
		return 0, domain.Internal("allocate configuration revision", err)
	}
	return revision, nil
}

func (s *Store) CreateConfiguration(ctx context.Context, cfg domain.Configuration) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO configurations(id, channel, revision, description, document_json, digest,
    state, author, created_at, updated_at, published_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		cfg.ID, cfg.Channel, cfg.Revision, cfg.Description, string(cfg.Document), cfg.Digest,
		cfg.State, cfg.Author, encodeTime(cfg.CreatedAt), encodeTime(cfg.UpdatedAt), nullableTime(cfg.PublishedAt),
	)
	return translateConstraint(err, "configuration_revision_exists", "configuration revision already exists")
}

func (s *Store) GetConfiguration(ctx context.Context, id string) (domain.Configuration, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT id, channel, revision, description, document_json, digest, state, author,
       created_at, updated_at, published_at
FROM configurations WHERE id = ?`, id)
	cfg, err := scanConfiguration(row)
	if err == sql.ErrNoRows {
		return domain.Configuration{}, domain.NotFound("configuration", id)
	}
	if err != nil {
		return domain.Configuration{}, domain.Internal("load configuration", err)
	}
	return cfg, nil
}

func (s *Store) ListConfigurations(ctx context.Context, filter ConfigurationFilter) ([]domain.Configuration, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	clauses := make([]string, 0, 2)
	args := make([]any, 0, 4)
	if strings.TrimSpace(filter.Channel) != "" {
		clauses = append(clauses, "channel = ?")
		args = append(args, strings.TrimSpace(strings.ToLower(filter.Channel)))
	}
	if filter.State != "" {
		clauses = append(clauses, "state = ?")
		args = append(args, filter.State)
	}
	query := `SELECT id, channel, revision, description, document_json, digest, state, author,
       created_at, updated_at, published_at FROM configurations`
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += " ORDER BY created_at DESC LIMIT ? OFFSET ?"
	args = append(args, limit, max(filter.Offset, 0))
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, domain.Internal("list configurations", err)
	}
	defer rows.Close()
	items := make([]domain.Configuration, 0)
	for rows.Next() {
		cfg, err := scanConfiguration(rows)
		if err != nil {
			return nil, domain.Internal("scan configuration", err)
		}
		items = append(items, cfg)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal("iterate configurations", err)
	}
	return items, nil
}

func (s *Store) UpdateConfiguration(ctx context.Context, cfg domain.Configuration) error {
	result, err := s.db.ExecContext(ctx, `
UPDATE configurations SET description = ?, document_json = ?, digest = ?, state = ?,
    updated_at = ?, published_at = ? WHERE id = ?`,
		cfg.Description, string(cfg.Document), cfg.Digest, cfg.State, encodeTime(cfg.UpdatedAt),
		nullableTime(cfg.PublishedAt), cfg.ID,
	)
	if err != nil {
		return domain.Internal("update configuration", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return domain.Internal("inspect configuration update", err)
	}
	if count == 0 {
		return domain.NotFound("configuration", cfg.ID)
	}
	return nil
}

func scanConfiguration(row scanner) (domain.Configuration, error) {
	var cfg domain.Configuration
	var document string
	var createdAt, updatedAt string
	var publishedAt sql.NullString
	if err := row.Scan(&cfg.ID, &cfg.Channel, &cfg.Revision, &cfg.Description, &document,
		&cfg.Digest, &cfg.State, &cfg.Author, &createdAt, &updatedAt, &publishedAt); err != nil {
		return domain.Configuration{}, err
	}
	cfg.Document = []byte(document)
	var err error
	if cfg.CreatedAt, err = parseTime(createdAt); err != nil {
		return domain.Configuration{}, err
	}
	if cfg.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return domain.Configuration{}, err
	}
	if cfg.PublishedAt, err = parseNullableTime(publishedAt); err != nil {
		return domain.Configuration{}, err
	}
	return cfg, nil
}
