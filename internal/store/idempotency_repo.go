package store

import (
	"context"
	"database/sql"
	"time"

	"fleetroll/internal/domain"
)

type IdempotencyRecord struct {
	Scope        string
	Key          string
	RequestHash  string
	StatusCode   int
	ResponseBody []byte
	CreatedAt    time.Time
	ExpiresAt    time.Time
}

func (s *Store) GetIdempotency(ctx context.Context, scope, key string) (IdempotencyRecord, error) {
	var record IdempotencyRecord
	var createdAt, expiresAt string
	err := s.db.QueryRowContext(ctx, `
SELECT scope, key, request_hash, status_code, response_body, created_at, expires_at
FROM idempotency_records WHERE scope = ? AND key = ?`, scope, key).Scan(
		&record.Scope, &record.Key, &record.RequestHash, &record.StatusCode,
		&record.ResponseBody, &createdAt, &expiresAt,
	)
	if err == sql.ErrNoRows {
		return IdempotencyRecord{}, domain.NotFound("idempotency_record", scope+":"+key)
	}
	if err != nil {
		return IdempotencyRecord{}, domain.Internal("load idempotency record", err)
	}
	if record.CreatedAt, err = parseTime(createdAt); err != nil {
		return IdempotencyRecord{}, domain.Internal("parse idempotency creation time", err)
	}
	if record.ExpiresAt, err = parseTime(expiresAt); err != nil {
		return IdempotencyRecord{}, domain.Internal("parse idempotency expiry time", err)
	}
	if time.Now().UTC().After(record.ExpiresAt) {
		if _, deleteErr := s.db.ExecContext(ctx,
			"DELETE FROM idempotency_records WHERE scope = ? AND key = ?", scope, key); deleteErr != nil {
			return IdempotencyRecord{}, domain.Internal("remove expired idempotency record", deleteErr)
		}
		return IdempotencyRecord{}, domain.NotFound("idempotency_record", scope+":"+key)
	}
	return record, nil
}

func (s *Store) SaveIdempotency(ctx context.Context, record IdempotencyRecord) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO idempotency_records(scope, key, request_hash, status_code, response_body,
    created_at, expires_at) VALUES(?, ?, ?, ?, ?, ?, ?)`,
		record.Scope, record.Key, record.RequestHash, record.StatusCode, record.ResponseBody,
		encodeTime(record.CreatedAt), encodeTime(record.ExpiresAt),
	)
	return translateConstraint(err, "idempotency_key_exists", "idempotency key was already stored")
}
