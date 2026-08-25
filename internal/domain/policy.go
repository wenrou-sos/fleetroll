package domain

import (
	"fmt"
	"math"
	"time"
)

type HealthPolicy struct {
	MinimumHealthyPercent float64       `json:"minimum_healthy_percent"`
	MinimumReportPercent  float64       `json:"minimum_report_percent"`
	ObservationWindow     time.Duration `json:"observation_window"`
	WaveTimeout           time.Duration `json:"wave_timeout"`
	DriftGracePeriod      time.Duration `json:"drift_grace_period"`
}

func DefaultHealthPolicy() HealthPolicy {
	return HealthPolicy{
		MinimumHealthyPercent: 90,
		MinimumReportPercent:  80,
		ObservationWindow:     30 * time.Second,
		WaveTimeout:           10 * time.Minute,
		DriftGracePeriod:      2 * time.Minute,
	}
}

func (p HealthPolicy) Validate() error {
	fields := make(map[string]string)
	if math.IsNaN(p.MinimumHealthyPercent) || p.MinimumHealthyPercent < 0 || p.MinimumHealthyPercent > 100 {
		fields["minimum_healthy_percent"] = "must be between 0 and 100"
	}
	if math.IsNaN(p.MinimumReportPercent) || p.MinimumReportPercent <= 0 || p.MinimumReportPercent > 100 {
		fields["minimum_report_percent"] = "must be greater than 0 and at most 100"
	}
	if p.ObservationWindow < time.Second || p.ObservationWindow > 24*time.Hour {
		fields["observation_window"] = "must be between 1s and 24h"
	}
	if p.WaveTimeout < p.ObservationWindow || p.WaveTimeout > 7*24*time.Hour {
		fields["wave_timeout"] = "must be at least the observation window and at most 168h"
	}
	if p.DriftGracePeriod < 0 || p.DriftGracePeriod > 7*24*time.Hour {
		fields["drift_grace_period"] = "must be between 0 and 168h"
	}
	if len(fields) > 0 {
		return Validation("invalid_health_policy", "health policy is invalid", fields)
	}
	return nil
}

type WaveObservation struct {
	Total       int     `json:"total"`
	Reported    int     `json:"reported"`
	Healthy     int     `json:"healthy"`
	Degraded    int     `json:"degraded"`
	Unhealthy   int     `json:"unhealthy"`
	Pending     int     `json:"pending"`
	ReportRate  float64 `json:"report_rate"`
	HealthyRate float64 `json:"healthy_rate"`
}

type PolicyDecision string

const (
	DecisionWait    PolicyDecision = "wait"
	DecisionAdvance PolicyDecision = "advance"
	DecisionPause   PolicyDecision = "pause"
)

type PolicyResult struct {
	Decision    PolicyDecision  `json:"decision"`
	Reason      string          `json:"reason"`
	Observation WaveObservation `json:"observation"`
}

func EvaluateWave(policy HealthPolicy, startedAt, now time.Time, assignments []Assignment) PolicyResult {
	observation := observeAssignments(assignments)
	elapsed := now.Sub(startedAt)
	if elapsed > policy.WaveTimeout {
		return PolicyResult{
			Decision:    DecisionPause,
			Reason:      fmt.Sprintf("wave exceeded timeout %s", policy.WaveTimeout),
			Observation: observation,
		}
	}
	if elapsed < policy.ObservationWindow {
		return PolicyResult{
			Decision:    DecisionWait,
			Reason:      "minimum observation window has not elapsed",
			Observation: observation,
		}
	}
	if observation.ReportRate < policy.MinimumReportPercent {
		return PolicyResult{
			Decision:    DecisionWait,
			Reason:      fmt.Sprintf("reporting coverage %.1f%% is below %.1f%%", observation.ReportRate, policy.MinimumReportPercent),
			Observation: observation,
		}
	}
	if observation.HealthyRate < policy.MinimumHealthyPercent {
		return PolicyResult{
			Decision:    DecisionPause,
			Reason:      fmt.Sprintf("healthy rate %.1f%% is below %.1f%%", observation.HealthyRate, policy.MinimumHealthyPercent),
			Observation: observation,
		}
	}
	return PolicyResult{Decision: DecisionAdvance, Reason: "wave policy passed", Observation: observation}
}

func observeAssignments(assignments []Assignment) WaveObservation {
	result := WaveObservation{Total: len(assignments)}
	for _, assignment := range assignments {
		if !assignment.ReportedTarget {
			result.Pending++
			continue
		}
		result.Reported++
		switch assignment.ObservedHealth {
		case HealthHealthy:
			result.Healthy++
		case HealthDegraded:
			result.Degraded++
		case HealthUnhealthy:
			result.Unhealthy++
		default:
			result.Pending++
		}
	}
	if result.Total > 0 {
		result.ReportRate = float64(result.Reported) * 100 / float64(result.Total)
	}
	if result.Reported > 0 {
		result.HealthyRate = float64(result.Healthy) * 100 / float64(result.Reported)
	}
	return result
}
