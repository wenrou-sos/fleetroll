package domain

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

type RolloutState string

const (
	RolloutDraft       RolloutState = "draft"
	RolloutScheduled   RolloutState = "scheduled"
	RolloutRunning     RolloutState = "running"
	RolloutPaused      RolloutState = "paused"
	RolloutCompleted   RolloutState = "completed"
	RolloutFailed      RolloutState = "failed"
	RolloutRollingBack RolloutState = "rolling_back"
	RolloutRolledBack  RolloutState = "rolled_back"
	RolloutCancelled   RolloutState = "cancelled"
)

type WaveState string

const (
	WavePending   WaveState = "pending"
	WaveActive    WaveState = "active"
	WaveCompleted WaveState = "completed"
	WavePaused    WaveState = "paused"
)

type AssignmentState string

const (
	AssignmentQueued   AssignmentState = "queued"
	AssignmentPending  AssignmentState = "pending"
	AssignmentApplied  AssignmentState = "applied"
	AssignmentRollback AssignmentState = "rollback"
	AssignmentRestored AssignmentState = "restored"
	AssignmentSkipped  AssignmentState = "skipped"
)

type Rollout struct {
	ID              string       `json:"id"`
	Name            string       `json:"name"`
	ConfigurationID string       `json:"configuration_id"`
	Selector        Selector     `json:"selector"`
	WavePercentages []int        `json:"wave_percentages"`
	Policy          HealthPolicy `json:"policy"`
	State           RolloutState `json:"state"`
	CurrentWave     int          `json:"current_wave"`
	PauseReason     string       `json:"pause_reason,omitempty"`
	CreatedBy       string       `json:"created_by"`
	CreatedAt       time.Time    `json:"created_at"`
	UpdatedAt       time.Time    `json:"updated_at"`
	ScheduledAt     *time.Time   `json:"scheduled_at,omitempty"`
	StartedAt       *time.Time   `json:"started_at,omitempty"`
	CompletedAt     *time.Time   `json:"completed_at,omitempty"`
}

type Wave struct {
	ID          string     `json:"id"`
	RolloutID   string     `json:"rollout_id"`
	Index       int        `json:"index"`
	Percentage  int        `json:"percentage"`
	State       WaveState  `json:"state"`
	DeviceCount int        `json:"device_count"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

type Assignment struct {
	ID               string          `json:"id"`
	RolloutID        string          `json:"rollout_id"`
	WaveIndex        int             `json:"wave_index"`
	DeviceID         string          `json:"device_id"`
	TargetRevision   string          `json:"target_revision"`
	PreviousRevision string          `json:"previous_revision,omitempty"`
	State            AssignmentState `json:"state"`
	AssignedAt       time.Time       `json:"assigned_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
	ReportedTarget   bool            `json:"reported_target"`
	ObservedHealth   HealthState     `json:"observed_health"`
}

func NewRollout(name, configurationID string, selector Selector, percentages []int, policy HealthPolicy, actor string, now time.Time) (Rollout, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 {
		return Rollout{}, Validation("invalid_rollout_name", "rollout name is invalid", map[string]string{
			"name": "must contain 1-120 characters",
		})
	}
	if strings.TrimSpace(configurationID) == "" {
		return Rollout{}, Validation("configuration_required", "configuration is required", map[string]string{
			"configuration_id": "must not be empty",
		})
	}
	if len(selector.Match) == 0 {
		return Rollout{}, Validation("selector_required", "rollout selector is required", nil)
	}
	percentages, err := ValidateWavePercentages(percentages)
	if err != nil {
		return Rollout{}, err
	}
	if err := policy.Validate(); err != nil {
		return Rollout{}, err
	}
	return Rollout{
		ID:              NewID("rol"),
		Name:            name,
		ConfigurationID: configurationID,
		Selector:        selector,
		WavePercentages: percentages,
		Policy:          policy,
		State:           RolloutDraft,
		CurrentWave:     -1,
		CreatedBy:       NormalizeActor(actor),
		CreatedAt:       now.UTC(),
		UpdatedAt:       now.UTC(),
	}, nil
}

func ValidateWavePercentages(percentages []int) ([]int, error) {
	if len(percentages) == 0 || len(percentages) > 10 {
		return nil, Validation("invalid_waves", "wave plan is invalid", map[string]string{
			"wave_percentages": "provide between 1 and 10 waves",
		})
	}
	copyOf := append([]int(nil), percentages...)
	total := 0
	for index, percentage := range copyOf {
		if percentage <= 0 || percentage > 100 {
			return nil, Validation("invalid_wave_percentage", "wave percentage is invalid", map[string]string{
				fmt.Sprintf("wave_percentages.%d", index): "must be between 1 and 100",
			})
		}
		total += percentage
	}
	if total != 100 {
		return nil, Validation("invalid_wave_total", "wave percentages must total 100", map[string]string{
			"wave_percentages": fmt.Sprintf("current total is %d", total),
		})
	}
	return copyOf, nil
}

func (r *Rollout) Start(now time.Time) error {
	if r.State != RolloutDraft && r.State != RolloutScheduled {
		return InvalidState("rollout_cannot_start", "rollout must be draft or scheduled to start")
	}
	startedAt := now.UTC()
	r.State = RolloutRunning
	r.CurrentWave = 0
	r.StartedAt = &startedAt
	r.UpdatedAt = startedAt
	r.PauseReason = ""
	return nil
}

func (r *Rollout) Pause(reason string, now time.Time) error {
	if r.State != RolloutRunning {
		return InvalidState("rollout_cannot_pause", "only a running rollout can be paused")
	}
	r.State = RolloutPaused
	r.PauseReason = strings.TrimSpace(reason)
	if r.PauseReason == "" {
		r.PauseReason = "paused by operator"
	}
	r.UpdatedAt = now.UTC()
	return nil
}

func (r *Rollout) Resume(now time.Time) error {
	if r.State != RolloutPaused {
		return InvalidState("rollout_cannot_resume", "only a paused rollout can be resumed")
	}
	r.State = RolloutRunning
	r.PauseReason = ""
	r.UpdatedAt = now.UTC()
	return nil
}

func (r *Rollout) Cancel(now time.Time) error {
	if r.State != RolloutDraft && r.State != RolloutScheduled {
		return InvalidState("rollout_cannot_cancel", "only a draft or scheduled rollout can be cancelled")
	}
	r.State = RolloutCancelled
	r.UpdatedAt = now.UTC()
	completedAt := now.UTC()
	r.CompletedAt = &completedAt
	return nil
}

func (r *Rollout) BeginRollback(now time.Time) error {
	switch r.State {
	case RolloutRunning, RolloutPaused, RolloutFailed, RolloutCompleted:
	default:
		return InvalidState("rollout_cannot_rollback", "rollout state does not allow rollback")
	}
	r.State = RolloutRollingBack
	r.PauseReason = ""
	r.UpdatedAt = now.UTC()
	r.CompletedAt = nil
	return nil
}

func (r *Rollout) Advance(totalWaves int, now time.Time) (bool, error) {
	if r.State != RolloutRunning {
		return false, InvalidState("rollout_cannot_advance", "only a running rollout can advance")
	}
	if totalWaves <= 0 || r.CurrentWave < 0 || r.CurrentWave >= totalWaves {
		return false, InvalidState("invalid_current_wave", "rollout current wave is inconsistent")
	}
	r.UpdatedAt = now.UTC()
	if r.CurrentWave == totalWaves-1 {
		r.State = RolloutCompleted
		completedAt := now.UTC()
		r.CompletedAt = &completedAt
		return true, nil
	}
	r.CurrentWave++
	return false, nil
}

func (r *Rollout) CompleteRollback(now time.Time) error {
	if r.State != RolloutRollingBack {
		return InvalidState("rollback_not_running", "rollout is not rolling back")
	}
	r.State = RolloutRolledBack
	r.UpdatedAt = now.UTC()
	completedAt := now.UTC()
	r.CompletedAt = &completedAt
	return nil
}

func PartitionDevices(rolloutID, targetRevision string, devices []Device, percentages []int, now time.Time) ([]Wave, []Assignment, error) {
	if len(devices) == 0 {
		return nil, nil, Conflict("selector_matches_no_devices", "rollout selector matches no active devices")
	}
	if _, err := ValidateWavePercentages(percentages); err != nil {
		return nil, nil, err
	}
	sorted := append([]Device(nil), devices...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	waves := make([]Wave, 0, len(percentages))
	assignments := make([]Assignment, 0, len(sorted))
	offset := 0
	cumulativePercentage := 0
	totalDevices := len(sorted)
	for entryIndex, percentage := range percentages {
		cumulativePercentage += percentage
		end := int(math.Round(float64(totalDevices) * float64(cumulativePercentage) / 100))
		if end > totalDevices {
			end = totalDevices
		}
		if end < offset {
			end = offset
		}
		count := end - offset
		if count == 0 {
			// A wave plan entry can round down to zero devices on small fleets
			// (for example two devices with [10, 90] rounds 10% of two to zero).
			// Dropping it silently collapses the canary stage so both devices
			// receive configuration at once and staged risk isolation is lost.
			// When enough devices remain to give every remaining plan entry at
			// least one device, keep this entry non-empty instead of skipping.
			remainingDevices := totalDevices - offset
			remainingEntries := len(percentages) - entryIndex
			if remainingEntries <= remainingDevices {
				count = 1
				end = offset + count
			}
		}
		if count == 0 {
			continue
		}
		index := len(waves)
		effectivePercentage := int(math.Round(float64(count) * 100 / float64(totalDevices)))
		if index > 0 {
			used := 0
			for _, existing := range waves {
				used += existing.Percentage
			}
			if end == totalDevices {
				effectivePercentage = 100 - used
			}
		}
		state := WavePending
		var startedAt *time.Time
		if index == 0 {
			state = WaveActive
			value := now.UTC()
			startedAt = &value
		}
		waves = append(waves, Wave{
			ID:          NewID("wav"),
			RolloutID:   rolloutID,
			Index:       index,
			Percentage:  effectivePercentage,
			State:       state,
			DeviceCount: count,
			StartedAt:   startedAt,
		})
		for _, device := range sorted[offset : offset+count] {
			assignmentState := AssignmentQueued
			if index == 0 {
				assignmentState = AssignmentPending
			}
			assignments = append(assignments, Assignment{
				ID:               NewID("asn"),
				RolloutID:        rolloutID,
				WaveIndex:        index,
				DeviceID:         device.ID,
				TargetRevision:   targetRevision,
				PreviousRevision: device.ReportedRevision,
				State:            assignmentState,
				AssignedAt:       now.UTC(),
				UpdatedAt:        now.UTC(),
				ObservedHealth:   HealthUnknown,
			})
		}
		offset += count
	}
	return waves, assignments, nil
}
