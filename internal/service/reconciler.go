package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"fleetroll/internal/clock"
	"fleetroll/internal/domain"
	"fleetroll/internal/store"
)

type Reconciler struct {
	repo     store.Repository
	tx       Transactor
	clock    clock.Clock
	logger   *slog.Logger
	interval time.Duration
	running  atomic.Bool
}

func NewReconciler(deps Dependencies, wallClock clock.Clock, logger *slog.Logger, interval time.Duration) *Reconciler {
	deps.validate()
	return &Reconciler{
		repo:     deps.Repository,
		tx:       deps.Transactor,
		clock:    wallClock,
		logger:   logger,
		interval: interval,
	}
}

func (r *Reconciler) Run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	r.reconcileAndLog(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.reconcileAndLog(ctx)
		}
	}
}

func (r *Reconciler) reconcileAndLog(ctx context.Context) {
	if err := r.RunOnce(ctx); err != nil && ctx.Err() == nil {
		r.logger.Error("rollout reconciliation failed", "error", err)
	}
}

func (r *Reconciler) RunOnce(ctx context.Context) error {
	if !r.running.CompareAndSwap(false, true) {
		return nil
	}
	defer r.running.Store(false)

	rollouts, err := r.repo.ListRollouts(ctx, store.RolloutFilter{
		States: []domain.RolloutState{domain.RolloutRunning, domain.RolloutRollingBack},
		Limit:  200,
	})
	if err != nil {
		return err
	}
	var failures []error
	for _, rollout := range rollouts {
		if err := r.reconcileOne(ctx, rollout.ID); err != nil {
			failures = append(failures, fmt.Errorf("rollout %s: %w", rollout.ID, err))
		}
	}
	return errors.Join(failures...)
}

func (r *Reconciler) reconcileOne(ctx context.Context, rolloutID string) error {
	return r.tx.WithinTx(ctx, func(repo store.Repository) error {
		rollout, err := repo.GetRollout(ctx, rolloutID)
		if err != nil {
			return err
		}
		switch rollout.State {
		case domain.RolloutRunning:
			return r.reconcileRunning(ctx, repo, &rollout)
		case domain.RolloutRollingBack:
			return r.reconcileRollback(ctx, repo, &rollout)
		default:
			return nil
		}
	})
}

func (r *Reconciler) reconcileRunning(ctx context.Context, repo store.Repository, rollout *domain.Rollout) error {
	waves, err := repo.ListWaves(ctx, rollout.ID)
	if err != nil {
		return err
	}
	if rollout.CurrentWave < 0 || rollout.CurrentWave >= len(waves) {
		return domain.InvalidState("invalid_current_wave", "running rollout has no valid active wave")
	}
	wave := waves[rollout.CurrentWave]
	if wave.StartedAt == nil {
		return domain.InvalidState("wave_not_started", "active rollout wave has no start time")
	}
	assignments, err := repo.ListAssignments(ctx, rollout.ID, &rollout.CurrentWave)
	if err != nil {
		return err
	}
	result := domain.EvaluateWave(rollout.Policy, *wave.StartedAt, r.clock.Now(), assignments)
	switch result.Decision {
	case domain.DecisionWait:
		return nil
	case domain.DecisionPause:
		return r.pauseForPolicy(ctx, repo, rollout, &wave, result)
	case domain.DecisionAdvance:
		return r.advanceWave(ctx, repo, rollout, waves, &wave, result)
	default:
		return domain.Internal("evaluate rollout policy", fmt.Errorf("unknown decision %q", result.Decision))
	}
}

func (r *Reconciler) pauseForPolicy(ctx context.Context, repo store.Repository, rollout *domain.Rollout, wave *domain.Wave, result domain.PolicyResult) error {
	now := r.clock.Now()
	previous := rollout.State
	if err := rollout.Pause(result.Reason, now); err != nil {
		return err
	}
	wave.State = domain.WavePaused
	if err := repo.UpdateWave(ctx, *wave); err != nil {
		return err
	}
	if err := repo.UpdateRollout(ctx, *rollout); err != nil {
		return err
	}
	event, err := domain.NewAuditEvent("rollout", rollout.ID, "policy_paused", "reconciler", map[string]any{
		"previous_state": previous,
		"wave":           wave.Index,
		"reason":         result.Reason,
		"observation":    result.Observation,
	}, now)
	if err != nil {
		return err
	}
	return repo.AppendAudit(ctx, event)
}

func (r *Reconciler) advanceWave(ctx context.Context, repo store.Repository, rollout *domain.Rollout, waves []domain.Wave, wave *domain.Wave, result domain.PolicyResult) error {
	now := r.clock.Now()
	wave.State = domain.WaveCompleted
	completedAt := now.UTC()
	wave.CompletedAt = &completedAt
	if err := repo.UpdateWave(ctx, *wave); err != nil {
		return err
	}
	completed, err := rollout.Advance(len(waves), now)
	if err != nil {
		return err
	}
	action := "wave_advanced"
	details := map[string]any{
		"completed_wave": wave.Index,
		"observation":    result.Observation,
	}
	if completed {
		action = "completed"
		details["wave_count"] = len(waves)
	} else {
		next := &waves[rollout.CurrentWave]
		next.State = domain.WaveActive
		startedAt := now.UTC()
		next.StartedAt = &startedAt
		if err := repo.UpdateWave(ctx, *next); err != nil {
			return err
		}
		assignments, err := repo.ListAssignments(ctx, rollout.ID, &rollout.CurrentWave)
		if err != nil {
			return err
		}
		for _, assignment := range assignments {
			if assignment.State != domain.AssignmentQueued {
				return domain.InvalidState("assignment_not_queued", "next wave contains an assignment that is not queued")
			}
			assignment.State = domain.AssignmentPending
			assignment.AssignedAt = now.UTC()
			assignment.UpdatedAt = now.UTC()
			if err := repo.UpdateAssignment(ctx, assignment); err != nil {
				return err
			}
		}
		details["active_wave"] = rollout.CurrentWave
	}
	if err := repo.UpdateRollout(ctx, *rollout); err != nil {
		return err
	}
	event, err := domain.NewAuditEvent("rollout", rollout.ID, action, "reconciler", details, now)
	if err != nil {
		return err
	}
	return repo.AppendAudit(ctx, event)
}

func (r *Reconciler) reconcileRollback(ctx context.Context, repo store.Repository, rollout *domain.Rollout) error {
	assignments, err := repo.ListAssignments(ctx, rollout.ID, nil)
	if err != nil {
		return err
	}
	pending := 0
	restorable := 0
	for _, assignment := range assignments {
		switch assignment.State {
		case domain.AssignmentRollback:
			restorable++
			pending++
		case domain.AssignmentRestored:
			restorable++
		case domain.AssignmentSkipped:
		default:
			return domain.InvalidState("invalid_rollback_assignment", "rollback contains an assignment in an unexpected state")
		}
	}
	if pending > 0 {
		return nil
	}
	now := r.clock.Now()
	if err := rollout.CompleteRollback(now); err != nil {
		return err
	}
	if err := repo.UpdateRollout(ctx, *rollout); err != nil {
		return err
	}
	event, err := domain.NewAuditEvent("rollout", rollout.ID, "rolled_back", "reconciler", map[string]any{
		"restored_devices": restorable,
		"total_devices":    len(assignments),
	}, now)
	if err != nil {
		return err
	}
	return repo.AppendAudit(ctx, event)
}
