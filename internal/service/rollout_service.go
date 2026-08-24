package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"fleetroll/internal/clock"
	"fleetroll/internal/domain"
	"fleetroll/internal/store"
)

type RolloutService struct {
	repo  store.Repository
	tx    Transactor
	clock clock.Clock
}

type CreateRolloutInput struct {
	Name            string
	ConfigurationID string
	Selector        map[string]string
	WavePercentages []int
	Policy          domain.HealthPolicy
	Actor           string
}

type RolloutDetail struct {
	Rollout     domain.Rollout      `json:"rollout"`
	Waves       []domain.Wave       `json:"waves"`
	Assignments []domain.Assignment `json:"assignments"`
}

func NewRolloutService(deps Dependencies, wallClock clock.Clock) *RolloutService {
	deps.validate()
	return &RolloutService{repo: deps.Repository, tx: deps.Transactor, clock: wallClock}
}

func (s *RolloutService) Create(ctx context.Context, input CreateRolloutInput) (domain.Rollout, error) {
	selector, err := domain.NewSelector(input.Selector)
	if err != nil {
		return domain.Rollout{}, err
	}
	if input.Policy == (domain.HealthPolicy{}) {
		input.Policy = domain.DefaultHealthPolicy()
	}
	now := s.clock.Now()
	rollout, err := domain.NewRollout(input.Name, strings.TrimSpace(input.ConfigurationID), selector,
		input.WavePercentages, input.Policy, input.Actor, now)
	if err != nil {
		return domain.Rollout{}, err
	}
	err = s.tx.WithinTx(ctx, func(repo store.Repository) error {
		cfg, err := repo.GetConfiguration(ctx, rollout.ConfigurationID)
		if err != nil {
			return err
		}
		if cfg.State != domain.ConfigurationPublished {
			return domain.InvalidState("configuration_not_published", "rollout requires a published configuration")
		}
		if err := repo.CreateRollout(ctx, rollout); err != nil {
			return err
		}
		event, err := domain.NewAuditEvent("rollout", rollout.ID, "created", input.Actor, map[string]any{
			"configuration_id": rollout.ConfigurationID,
			"selector":         rollout.Selector,
			"waves":            rollout.WavePercentages,
		}, now)
		if err != nil {
			return err
		}
		return repo.AppendAudit(ctx, event)
	})
	if err != nil {
		return domain.Rollout{}, err
	}
	return rollout, nil
}

func (s *RolloutService) Start(ctx context.Context, id, actor string) (RolloutDetail, error) {
	var detail RolloutDetail
	now := s.clock.Now()
	err := s.tx.WithinTx(ctx, func(repo store.Repository) error {
		rollout, err := repo.GetRollout(ctx, strings.TrimSpace(id))
		if err != nil {
			return err
		}
		cfg, err := repo.GetConfiguration(ctx, rollout.ConfigurationID)
		if err != nil {
			return err
		}
		if cfg.State != domain.ConfigurationPublished {
			return domain.InvalidState("configuration_not_published", "rollout configuration is not published")
		}
		devices, err := repo.ListDevices(ctx, store.DeviceFilter{Status: domain.DeviceActive, Limit: 500})
		if err != nil {
			return err
		}
		matched := make([]domain.Device, 0)
		for _, device := range devices {
			if rollout.Selector.Matches(device.Labels) {
				matched = append(matched, device)
			}
		}
		if err := rollout.Start(now); err != nil {
			return err
		}
		target := fmt.Sprintf("%s@%d", cfg.Channel, cfg.Revision)
		waves, assignments, err := domain.PartitionDevices(rollout.ID, target, matched, rollout.WavePercentages, now)
		if err != nil {
			return err
		}
		if err := repo.UpdateRollout(ctx, rollout); err != nil {
			return err
		}
		if err := repo.ReplaceWaves(ctx, rollout.ID, waves); err != nil {
			return err
		}
		if err := repo.ReplaceAssignments(ctx, rollout.ID, assignments); err != nil {
			return err
		}
		event, err := domain.NewAuditEvent("rollout", rollout.ID, "started", actor, map[string]any{
			"target_revision": target,
			"device_count":    len(assignments),
			"wave_count":      len(waves),
		}, now)
		if err != nil {
			return err
		}
		if err := repo.AppendAudit(ctx, event); err != nil {
			return err
		}
		detail = RolloutDetail{Rollout: rollout, Waves: waves, Assignments: assignments}
		return nil
	})
	if err != nil {
		return RolloutDetail{}, err
	}
	return detail, nil
}

func (s *RolloutService) Pause(ctx context.Context, id, reason, actor string) (domain.Rollout, error) {
	return s.changeState(ctx, id, actor, "paused", func(repo store.Repository, rollout *domain.Rollout, now time.Time) error {
		if err := rollout.Pause(reason, now); err != nil {
			return err
		}
		waves, err := repo.ListWaves(ctx, rollout.ID)
		if err != nil {
			return err
		}
		if rollout.CurrentWave >= 0 && rollout.CurrentWave < len(waves) {
			waves[rollout.CurrentWave].State = domain.WavePaused
			return repo.UpdateWave(ctx, waves[rollout.CurrentWave])
		}
		return nil
	})
}

func (s *RolloutService) Resume(ctx context.Context, id, actor string) (domain.Rollout, error) {
	return s.changeState(ctx, id, actor, "resumed", func(repo store.Repository, rollout *domain.Rollout, now time.Time) error {
		if err := rollout.Resume(now); err != nil {
			return err
		}
		waves, err := repo.ListWaves(ctx, rollout.ID)
		if err != nil {
			return err
		}
		if rollout.CurrentWave >= 0 && rollout.CurrentWave < len(waves) {
			waves[rollout.CurrentWave].State = domain.WaveActive
			startedAt := now.UTC()
			waves[rollout.CurrentWave].StartedAt = &startedAt
			return repo.UpdateWave(ctx, waves[rollout.CurrentWave])
		}
		return nil
	})
}

func (s *RolloutService) Cancel(ctx context.Context, id, actor string) (domain.Rollout, error) {
	return s.changeState(ctx, id, actor, "cancelled", func(_ store.Repository, rollout *domain.Rollout, now time.Time) error {
		return rollout.Cancel(now)
	})
}

func (s *RolloutService) Rollback(ctx context.Context, id, actor string) (domain.Rollout, error) {
	return s.changeState(ctx, id, actor, "rollback_started", func(repo store.Repository, rollout *domain.Rollout, now time.Time) error {
		if err := rollout.BeginRollback(now); err != nil {
			return err
		}
		assignments, err := repo.ListAssignments(ctx, rollout.ID, nil)
		if err != nil {
			return err
		}
		for _, assignment := range assignments {
			assignment.UpdatedAt = now.UTC()
			assignment.ReportedTarget = false
			assignment.ObservedHealth = domain.HealthUnknown
			if assignment.PreviousRevision != "" {
				assignment.State = domain.AssignmentRollback
			} else {
				assignment.State = domain.AssignmentSkipped
			}
			if err := repo.UpdateAssignment(ctx, assignment); err != nil {
				return err
			}
		}
		return nil
	})
}

type transitionFunc func(store.Repository, *domain.Rollout, time.Time) error

func (s *RolloutService) changeState(ctx context.Context, id, actor, action string, transition transitionFunc) (domain.Rollout, error) {
	var changed domain.Rollout
	now := s.clock.Now()
	err := s.tx.WithinTx(ctx, func(repo store.Repository) error {
		rollout, err := repo.GetRollout(ctx, strings.TrimSpace(id))
		if err != nil {
			return err
		}
		previous := rollout.State
		if err := transition(repo, &rollout, now); err != nil {
			return err
		}
		if err := repo.UpdateRollout(ctx, rollout); err != nil {
			return err
		}
		event, err := domain.NewAuditEvent("rollout", rollout.ID, action, actor, map[string]any{
			"previous_state": previous,
			"state":          rollout.State,
			"reason":         rollout.PauseReason,
		}, now)
		if err != nil {
			return err
		}
		if err := repo.AppendAudit(ctx, event); err != nil {
			return err
		}
		changed = rollout
		return nil
	})
	if err != nil {
		return domain.Rollout{}, err
	}
	return changed, nil
}

func (s *RolloutService) Get(ctx context.Context, id string) (RolloutDetail, error) {
	rollout, err := s.repo.GetRollout(ctx, strings.TrimSpace(id))
	if err != nil {
		return RolloutDetail{}, err
	}
	waves, err := s.repo.ListWaves(ctx, rollout.ID)
	if err != nil {
		return RolloutDetail{}, err
	}
	assignments, err := s.repo.ListAssignments(ctx, rollout.ID, nil)
	if err != nil {
		return RolloutDetail{}, err
	}
	return RolloutDetail{Rollout: rollout, Waves: waves, Assignments: assignments}, nil
}

func (s *RolloutService) List(ctx context.Context, states []domain.RolloutState, page Page) ([]domain.Rollout, error) {
	page = page.normalized(200)
	for _, state := range states {
		if !validRolloutState(state) {
			return nil, domain.Validation("invalid_rollout_state", "rollout state filter is invalid", nil)
		}
	}
	return s.repo.ListRollouts(ctx, store.RolloutFilter{States: states, Limit: page.Limit, Offset: page.Offset})
}

func validRolloutState(state domain.RolloutState) bool {
	switch state {
	case domain.RolloutDraft, domain.RolloutScheduled, domain.RolloutRunning, domain.RolloutPaused,
		domain.RolloutCompleted, domain.RolloutFailed, domain.RolloutRollingBack,
		domain.RolloutRolledBack, domain.RolloutCancelled:
		return true
	default:
		return false
	}
}
