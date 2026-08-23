package domain

import (
	"fmt"
	"testing"
	"time"
)

func TestPartitionDevicesCreatesStableNonEmptyWaves(t *testing.T) {
	now := time.Date(2026, 8, 23, 12, 0, 0, 0, time.UTC)
	devices := make([]Device, 0, 7)
	for index := 7; index >= 1; index-- {
		devices = append(devices, Device{ID: fmt.Sprintf("device-%02d", index)})
	}
	waves, assignments, err := PartitionDevices("rollout-1", "stable@3", devices, []int{10, 30, 60}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(waves) != 3 || len(assignments) != 7 {
		t.Fatalf("waves=%d assignments=%d", len(waves), len(assignments))
	}
	for _, wave := range waves {
		if wave.DeviceCount == 0 {
			t.Fatalf("empty wave created: %#v", wave)
		}
	}
	if assignments[0].DeviceID != "device-01" || assignments[0].State != AssignmentPending {
		t.Fatalf("first assignment is not deterministic and active: %#v", assignments[0])
	}
	if assignments[len(assignments)-1].State != AssignmentQueued {
		t.Fatalf("future assignment should be queued: %#v", assignments[len(assignments)-1])
	}
}

func TestPartitionDevicesCollapsesPlanForSmallFleet(t *testing.T) {
	now := time.Now().UTC()
	waves, assignments, err := PartitionDevices("rollout-1", "stable@1", []Device{{ID: "only-device"}}, []int{10, 30, 60}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(waves) != 1 || waves[0].Percentage != 100 || waves[0].DeviceCount != 1 {
		t.Fatalf("small fleet was not collapsed: %#v", waves)
	}
	if len(assignments) != 1 || assignments[0].WaveIndex != 0 {
		t.Fatalf("unexpected assignments: %#v", assignments)
	}
}

func TestRolloutStateTransitions(t *testing.T) {
	now := time.Now().UTC()
	selector, err := NewSelector(map[string]string{"site": "shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	rollout, err := NewRollout("Production", "cfg-1", selector, []int{50, 50}, DefaultHealthPolicy(), "alice", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := rollout.Start(now); err != nil {
		t.Fatal(err)
	}
	if err := rollout.Pause("investigate", now); err != nil {
		t.Fatal(err)
	}
	if err := rollout.Resume(now); err != nil {
		t.Fatal(err)
	}
	completed, err := rollout.Advance(2, now)
	if err != nil || completed || rollout.CurrentWave != 1 {
		t.Fatalf("first advance: completed=%v wave=%d err=%v", completed, rollout.CurrentWave, err)
	}
	completed, err = rollout.Advance(2, now)
	if err != nil || !completed || rollout.State != RolloutCompleted {
		t.Fatalf("completion: completed=%v state=%s err=%v", completed, rollout.State, err)
	}
	if err := rollout.Cancel(now); err == nil {
		t.Fatal("completed rollout was cancelled")
	}
}
