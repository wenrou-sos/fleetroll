package service

import (
	"context"
	"strings"
	"time"

	"fleetroll/internal/clock"
	"fleetroll/internal/domain"
	"fleetroll/internal/store"
)

type DeviceService struct {
	repo  store.Repository
	tx    Transactor
	clock clock.Clock
}

type RegisterDeviceInput struct {
	ID     string
	Name   string
	Labels map[string]string
	Actor  string
}

type ReportDeviceInput struct {
	Sequence         uint64
	ReportedRevision string
	Health           domain.HealthState
	Message          string
	ReportedAt       time.Time
	Actor            string
}

type ReportResult struct {
	Device  domain.Device `json:"device"`
	Applied bool          `json:"applied"`
}

func NewDeviceService(deps Dependencies, wallClock clock.Clock) *DeviceService {
	deps.validate()
	return &DeviceService{repo: deps.Repository, tx: deps.Transactor, clock: wallClock}
}

func (s *DeviceService) Register(ctx context.Context, input RegisterDeviceInput) (domain.Device, error) {
	now := s.clock.Now()
	device, err := domain.NewDevice(input.ID, input.Name, input.Labels, now)
	if err != nil {
		return domain.Device{}, err
	}
	event, err := domain.NewAuditEvent("device", device.ID, "registered", input.Actor, map[string]any{
		"name":   device.Name,
		"labels": device.Labels,
	}, now)
	if err != nil {
		return domain.Device{}, err
	}
	if err := s.tx.WithinTx(ctx, func(repo store.Repository) error {
		if err := repo.CreateDevice(ctx, device); err != nil {
			return err
		}
		return repo.AppendAudit(ctx, event)
	}); err != nil {
		return domain.Device{}, err
	}
	return device, nil
}

func (s *DeviceService) Report(ctx context.Context, id string, input ReportDeviceInput) (ReportResult, error) {
	var result ReportResult
	now := s.clock.Now()
	operationCtx := context.WithoutCancel(ctx)
	err := s.tx.WithinTx(operationCtx, func(repo store.Repository) error {
		device, err := repo.GetDevice(operationCtx, strings.TrimSpace(id))
		if err != nil {
			return err
		}
		applied, err := device.ApplyReport(domain.DeviceReport{
			Sequence:         input.Sequence,
			ReportedRevision: strings.TrimSpace(input.ReportedRevision),
			Health:           input.Health,
			Message:          input.Message,
			ReportedAt:       input.ReportedAt,
		}, now)
		if err != nil {
			return err
		}
		result = ReportResult{Device: device, Applied: applied}
		if !applied {
			return nil
		}
		if err := repo.UpdateDevice(operationCtx, device); err != nil {
			return err
		}
		if err := repo.SynchronizeAssignmentsForDevice(operationCtx, device, now); err != nil {
			return err
		}
		event, err := domain.NewAuditEvent("device", device.ID, "reported", input.Actor, map[string]any{
			"sequence":          device.LastSequence,
			"reported_revision": device.ReportedRevision,
			"health":            device.Health,
		}, now)
		if err != nil {
			return err
		}
		return repo.AppendAudit(operationCtx, event)
	})
	if err != nil {
		return ReportResult{}, err
	}
	return result, nil
}

func (s *DeviceService) Get(ctx context.Context, id string) (domain.Device, error) {
	return s.repo.GetDevice(ctx, strings.TrimSpace(id))
}

func (s *DeviceService) List(ctx context.Context, status domain.DeviceStatus, page Page) ([]domain.Device, error) {
	page = page.normalized(500)
	if status != "" && status != domain.DeviceActive && status != domain.DeviceRetired {
		return nil, domain.Validation("invalid_device_status", "device status filter is invalid", map[string]string{
			"status": "must be active or retired",
		})
	}
	return s.repo.ListDevices(ctx, store.DeviceFilter{Status: status, Limit: page.Limit, Offset: page.Offset})
}
