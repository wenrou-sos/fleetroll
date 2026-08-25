package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"fleetroll/internal/domain"

	_ "modernc.org/sqlite"
)

type dbtx interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type Repository interface {
	Ping(context.Context) error
	CreateDevice(context.Context, domain.Device) error
	GetDevice(context.Context, string) (domain.Device, error)
	ListDevices(context.Context, DeviceFilter) ([]domain.Device, error)
	UpdateDevice(context.Context, domain.Device) error
	NextConfigurationRevision(context.Context, string) (int, error)
	CreateConfiguration(context.Context, domain.Configuration) error
	GetConfiguration(context.Context, string) (domain.Configuration, error)
	ListConfigurations(context.Context, ConfigurationFilter) ([]domain.Configuration, error)
	UpdateConfiguration(context.Context, domain.Configuration) error
	CreateRollout(context.Context, domain.Rollout) error
	GetRollout(context.Context, string) (domain.Rollout, error)
	ListRollouts(context.Context, RolloutFilter) ([]domain.Rollout, error)
	UpdateRollout(context.Context, domain.Rollout) error
	ReplaceWaves(context.Context, string, []domain.Wave) error
	ListWaves(context.Context, string) ([]domain.Wave, error)
	UpdateWave(context.Context, domain.Wave) error
	ReplaceAssignments(context.Context, string, []domain.Assignment) error
	ListAssignments(context.Context, string, *int) ([]domain.Assignment, error)
	UpdateAssignment(context.Context, domain.Assignment) error
	SynchronizeAssignmentsForDevice(context.Context, domain.Device, time.Time) error
	ListDrift(context.Context, time.Time, time.Duration) ([]domain.DriftRecord, error)
	AppendAudit(context.Context, domain.AuditEvent) error
	ListAudit(context.Context, AuditFilter) ([]domain.AuditEvent, error)
	GetIdempotency(context.Context, string, string) (IdempotencyRecord, error)
	SaveIdempotency(context.Context, IdempotencyRecord) error
}

type Store struct {
	db   dbtx
	root *sql.DB
}

func Open(ctx context.Context, path string) (*Store, error) {
	dsn := path
	if path == ":memory:" {
		dsn = "file:fleetroll-memory?mode=memory&cache=shared"
	} else if !strings.HasPrefix(path, "file:") {
		dsn = "file:" + path
	}
	dsn += delimiter(dsn) + "_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	db.SetConnMaxIdleTime(5 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	if err := migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db, root: db}, nil
}

func delimiter(dsn string) string {
	if strings.Contains(dsn, "?") {
		return "&"
	}
	return "?"
}

func (s *Store) Close() error {
	if s.root == nil {
		return nil
	}
	return s.root.Close()
}

func (s *Store) Ping(ctx context.Context) error {
	if s.root != nil {
		return s.root.PingContext(ctx)
	}
	var one int
	return s.db.QueryRowContext(ctx, "SELECT 1").Scan(&one)
}

func (s *Store) WithinTx(ctx context.Context, fn func(Repository) error) error {
	if s.root == nil {
		return errors.New("nested transactions are not supported")
	}
	tx, err := s.root.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	txStore := &Store{db: tx}
	if err := fn(txStore); err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("rollback transaction: %w", rollbackErr))
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

func translateConstraint(err error, code, message string) error {
	if err == nil {
		return nil
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "unique constraint") || strings.Contains(lower, "primary key") {
		return domain.Conflict(code, message)
	}
	return domain.Internal("persistence operation failed", err)
}

func encodeTime(value time.Time) string { return value.UTC().Format(time.RFC3339Nano) }

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return encodeTime(*value)
}

func parseTime(value string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse stored time %q: %w", value, err)
	}
	return parsed.UTC(), nil
}

func parseNullableTime(value sql.NullString) (*time.Time, error) {
	if !value.Valid {
		return nil, nil
	}
	parsed, err := parseTime(value.String)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}
