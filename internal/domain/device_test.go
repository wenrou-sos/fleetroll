package domain

import (
	"testing"
	"time"
)

func TestDeviceReportsAreMonotonicAndIdempotent(t *testing.T) {
	now := time.Date(2026, 8, 23, 10, 0, 0, 0, time.UTC)
	device, err := NewDevice("gateway-01", "Gateway 01", map[string]string{"Site": "shanghai"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if device.Labels["site"] != "shanghai" {
		t.Fatalf("labels were not normalized: %#v", device.Labels)
	}

	applied, err := device.ApplyReport(DeviceReport{
		Sequence: 1, ReportedRevision: "stable@1", Health: HealthHealthy,
	}, now.Add(time.Second))
	if err != nil || !applied {
		t.Fatalf("first report: applied=%v err=%v", applied, err)
	}
	applied, err = device.ApplyReport(DeviceReport{
		Sequence: 1, ReportedRevision: "stable@2", Health: HealthUnhealthy,
	}, now.Add(2*time.Second))
	if err != nil || applied {
		t.Fatalf("replay: applied=%v err=%v", applied, err)
	}
	if device.ReportedRevision != "stable@1" || device.Health != HealthHealthy {
		t.Fatalf("replay changed device: %#v", device)
	}
	_, err = device.ApplyReport(DeviceReport{Sequence: 0, Health: HealthHealthy}, now)
	if err == nil {
		t.Fatal("zero sequence was accepted")
	}
}

func TestDeviceRejectsFutureAndStaleReports(t *testing.T) {
	now := time.Date(2026, 8, 23, 10, 0, 0, 0, time.UTC)
	device, err := NewDevice("sensor.7", "Sensor 7", nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := device.ApplyReport(DeviceReport{
		Sequence: 1, Health: HealthHealthy, ReportedAt: now.Add(3 * time.Minute),
	}, now); err == nil {
		t.Fatal("far-future report was accepted")
	}
	if _, err := device.ApplyReport(DeviceReport{Sequence: 2, Health: HealthHealthy}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := device.ApplyReport(DeviceReport{Sequence: 1, Health: HealthHealthy}, now); err == nil {
		t.Fatal("stale report was accepted")
	}
}
