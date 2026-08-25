package domain

import (
	"sort"
	"strings"
	"time"
)

type DeviceStatus string

const (
	DeviceActive  DeviceStatus = "active"
	DeviceRetired DeviceStatus = "retired"
)

type HealthState string

const (
	HealthUnknown   HealthState = "unknown"
	HealthHealthy   HealthState = "healthy"
	HealthDegraded  HealthState = "degraded"
	HealthUnhealthy HealthState = "unhealthy"
)

type Device struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Labels           map[string]string `json:"labels"`
	Status           DeviceStatus      `json:"status"`
	LastSequence     uint64            `json:"last_sequence"`
	ReportedRevision string            `json:"reported_revision,omitempty"`
	Health           HealthState       `json:"health"`
	HealthMessage    string            `json:"health_message,omitempty"`
	LastSeenAt       *time.Time        `json:"last_seen_at,omitempty"`
	CreatedAt        time.Time         `json:"created_at"`
	UpdatedAt        time.Time         `json:"updated_at"`
}

type DeviceReport struct {
	Sequence         uint64
	ReportedRevision string
	Health           HealthState
	Message          string
	ReportedAt       time.Time
}

func NewDevice(id, name string, labels map[string]string, now time.Time) (Device, error) {
	id = strings.TrimSpace(id)
	name = strings.TrimSpace(name)
	if err := ValidateIdentifier("id", id); err != nil {
		return Device{}, err
	}
	if name == "" || len(name) > 120 {
		return Device{}, Validation("invalid_device_name", "device name is invalid", map[string]string{
			"name": "must contain 1-120 characters",
		})
	}
	normalized, err := NormalizeLabels(labels)
	if err != nil {
		return Device{}, err
	}
	return Device{
		ID:        id,
		Name:      name,
		Labels:    normalized,
		Status:    DeviceActive,
		Health:    HealthUnknown,
		CreatedAt: now.UTC(),
		UpdatedAt: now.UTC(),
	}, nil
}

func NormalizeLabels(labels map[string]string) (map[string]string, error) {
	if len(labels) > 32 {
		return nil, Validation("too_many_labels", "device has too many labels", map[string]string{
			"labels": "at most 32 labels are allowed",
		})
	}
	normalized := make(map[string]string, len(labels))
	for key, value := range labels {
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if err := ValidateIdentifier("labels."+key, key); err != nil {
			return nil, err
		}
		if value == "" || len(value) > 100 {
			return nil, Validation("invalid_label_value", "label value is invalid", map[string]string{
				"labels." + key: "must contain 1-100 characters",
			})
		}
		normalized[key] = value
	}
	return normalized, nil
}

func (d *Device) ApplyReport(report DeviceReport, now time.Time) (bool, error) {
	if d.Status == DeviceRetired {
		return false, InvalidState("device_retired", "retired devices cannot report state")
	}
	if report.Sequence == 0 {
		return false, Validation("invalid_sequence", "report sequence is invalid", map[string]string{
			"sequence": "must be greater than zero",
		})
	}
	if report.Sequence < d.LastSequence {
		return false, Conflict("stale_device_report", "report sequence is older than the stored sequence")
	}
	if report.Sequence == d.LastSequence {
		return false, nil
	}
	if !report.Health.Valid() {
		return false, Validation("invalid_health", "health state is invalid", map[string]string{
			"health": "must be healthy, degraded, or unhealthy",
		})
	}
	if len(report.Message) > 500 {
		return false, Validation("health_message_too_long", "health message is too long", map[string]string{
			"message": "must contain at most 500 characters",
		})
	}
	reportedAt := report.ReportedAt.UTC()
	if reportedAt.IsZero() {
		reportedAt = now.UTC()
	}
	if reportedAt.After(now.Add(2 * time.Minute)) {
		return false, Validation("future_report", "reported time is too far in the future", map[string]string{
			"reported_at": "must not exceed server time by more than two minutes",
		})
	}
	d.LastSequence = report.Sequence
	d.ReportedRevision = strings.TrimSpace(report.ReportedRevision)
	d.Health = report.Health
	d.HealthMessage = strings.TrimSpace(report.Message)
	d.LastSeenAt = &reportedAt
	d.UpdatedAt = now.UTC()
	return true, nil
}

func (h HealthState) Valid() bool {
	return h == HealthHealthy || h == HealthDegraded || h == HealthUnhealthy
}

func (d Device) Online(now time.Time, offlineAfter time.Duration) bool {
	return d.LastSeenAt != nil && now.Sub(*d.LastSeenAt) <= offlineAfter
}

func SortedLabelKeys(labels map[string]string) []string {
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
