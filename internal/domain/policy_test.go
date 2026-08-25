package domain

import (
	"testing"
	"time"
)

func TestEvaluateWaveWaitAdvanceAndPause(t *testing.T) {
	started := time.Date(2026, 8, 23, 12, 0, 0, 0, time.UTC)
	policy := HealthPolicy{
		MinimumHealthyPercent: 75,
		MinimumReportPercent:  50,
		ObservationWindow:     time.Minute,
		WaveTimeout:           10 * time.Minute,
		DriftGracePeriod:      time.Minute,
	}
	assignments := []Assignment{
		{ReportedTarget: true, ObservedHealth: HealthHealthy},
		{ReportedTarget: true, ObservedHealth: HealthHealthy},
		{ReportedTarget: true, ObservedHealth: HealthHealthy},
		{ReportedTarget: true, ObservedHealth: HealthUnhealthy},
	}
	if result := EvaluateWave(policy, started, started.Add(30*time.Second), assignments); result.Decision != DecisionWait {
		t.Fatalf("before observation window: %#v", result)
	}
	if result := EvaluateWave(policy, started, started.Add(2*time.Minute), assignments); result.Decision != DecisionAdvance {
		t.Fatalf("passing policy did not advance: %#v", result)
	}
	assignments[1].ObservedHealth = HealthUnhealthy
	if result := EvaluateWave(policy, started, started.Add(2*time.Minute), assignments); result.Decision != DecisionPause {
		t.Fatalf("unhealthy policy did not pause: %#v", result)
	}
}
