package domain

import (
	"encoding/json"
	"strings"
	"time"
)

type AuditEvent struct {
	ID        string          `json:"id"`
	Category  string          `json:"category"`
	SubjectID string          `json:"subject_id"`
	Action    string          `json:"action"`
	Actor     string          `json:"actor"`
	Details   json.RawMessage `json:"details"`
	CreatedAt time.Time       `json:"created_at"`
}

func NewAuditEvent(category, subjectID, action, actor string, details any, now time.Time) (AuditEvent, error) {
	category = strings.TrimSpace(category)
	action = strings.TrimSpace(action)
	if category == "" || action == "" || strings.TrimSpace(subjectID) == "" {
		return AuditEvent{}, Validation("invalid_audit_event", "audit event identity is incomplete", nil)
	}
	encoded, err := json.Marshal(details)
	if err != nil {
		return AuditEvent{}, Internal("encode audit details", err)
	}
	return AuditEvent{
		ID:        NewID("evt"),
		Category:  category,
		SubjectID: subjectID,
		Action:    action,
		Actor:     NormalizeActor(actor),
		Details:   encoded,
		CreatedAt: now.UTC(),
	}, nil
}

type DriftRecord struct {
	DeviceID         string        `json:"device_id"`
	DeviceName       string        `json:"device_name"`
	RolloutID        string        `json:"rollout_id"`
	DesiredRevision  string        `json:"desired_revision"`
	ReportedRevision string        `json:"reported_revision,omitempty"`
	Health           HealthState   `json:"health"`
	AssignedAt       time.Time     `json:"assigned_at"`
	DriftAge         time.Duration `json:"drift_age"`
	WithinGrace      bool          `json:"within_grace"`
	Offline          bool          `json:"offline"`
}
