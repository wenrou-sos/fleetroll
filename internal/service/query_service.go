package service

import (
	"context"
	"time"

	"fleetroll/internal/clock"
	"fleetroll/internal/domain"
	"fleetroll/internal/store"
)

type QueryService struct {
	repo         store.Repository
	clock        clock.Clock
	offlineAfter time.Duration
}

func NewQueryService(repo store.Repository, wallClock clock.Clock, offlineAfter time.Duration) *QueryService {
	return &QueryService{repo: repo, clock: wallClock, offlineAfter: offlineAfter}
}

func (s *QueryService) Drift(ctx context.Context, includeGrace bool) ([]domain.DriftRecord, error) {
	records, err := s.repo.ListDrift(ctx, s.clock.Now(), s.offlineAfter)
	if err != nil {
		return nil, err
	}
	if includeGrace {
		return records, nil
	}
	filtered := make([]domain.DriftRecord, 0, len(records))
	for _, record := range records {
		if !record.WithinGrace {
			filtered = append(filtered, record)
		}
	}
	return filtered, nil
}

func (s *QueryService) Audit(ctx context.Context, category, subjectID string, page Page) ([]domain.AuditEvent, error) {
	page = page.normalized(500)
	return s.repo.ListAudit(ctx, store.AuditFilter{
		Category:  category,
		SubjectID: subjectID,
		Limit:     page.Limit,
		Offset:    page.Offset,
	})
}
