package service

import (
	"context"
	"encoding/json"
	"strings"

	"fleetroll/internal/clock"
	"fleetroll/internal/domain"
	"fleetroll/internal/store"
)

type ConfigurationService struct {
	repo     store.Repository
	tx       Transactor
	clock    clock.Clock
	maxBytes int
}

type CreateConfigurationInput struct {
	Channel     string
	Description string
	Document    json.RawMessage
	Actor       string
}

type UpdateConfigurationInput struct {
	Description string
	Document    json.RawMessage
	Actor       string
}

func NewConfigurationService(deps Dependencies, wallClock clock.Clock, maxBytes int) *ConfigurationService {
	deps.validate()
	return &ConfigurationService{repo: deps.Repository, tx: deps.Transactor, clock: wallClock, maxBytes: maxBytes}
}

func (s *ConfigurationService) Create(ctx context.Context, input CreateConfigurationInput) (domain.Configuration, error) {
	var created domain.Configuration
	now := s.clock.Now()
	err := s.tx.WithinTx(ctx, func(repo store.Repository) error {
		channel := strings.TrimSpace(strings.ToLower(input.Channel))
		revision, err := repo.NextConfigurationRevision(ctx, channel)
		if err != nil {
			return err
		}
		created, err = domain.NewConfiguration(channel, input.Description, input.Actor, revision, input.Document, s.maxBytes, now)
		if err != nil {
			return err
		}
		if err := repo.CreateConfiguration(ctx, created); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return domain.Configuration{}, err
	}
	event, err := domain.NewAuditEvent("configuration", created.ID, "draft_created", input.Actor, map[string]any{
		"channel":  created.Channel,
		"revision": created.Revision,
		"digest":   created.Digest,
	}, now)
	if err != nil {
		return domain.Configuration{}, err
	}
	if err := s.repo.AppendAudit(ctx, event); err != nil {
		return domain.Configuration{}, err
	}
	return created, nil
}

func (s *ConfigurationService) Update(ctx context.Context, id string, input UpdateConfigurationInput) (domain.Configuration, error) {
	var updated domain.Configuration
	now := s.clock.Now()
	err := s.tx.WithinTx(ctx, func(repo store.Repository) error {
		cfg, err := repo.GetConfiguration(ctx, strings.TrimSpace(id))
		if err != nil {
			return err
		}
		if err := cfg.Replace(input.Description, input.Document, s.maxBytes, now); err != nil {
			return err
		}
		if err := repo.UpdateConfiguration(ctx, cfg); err != nil {
			return err
		}
		event, err := domain.NewAuditEvent("configuration", cfg.ID, "draft_updated", input.Actor, map[string]any{
			"digest": cfg.Digest,
		}, now)
		if err != nil {
			return err
		}
		if err := repo.AppendAudit(ctx, event); err != nil {
			return err
		}
		updated = cfg
		return nil
	})
	if err != nil {
		return domain.Configuration{}, err
	}
	return updated, nil
}

func (s *ConfigurationService) Publish(ctx context.Context, id, actor string) (domain.Configuration, error) {
	var published domain.Configuration
	now := s.clock.Now()
	err := s.tx.WithinTx(ctx, func(repo store.Repository) error {
		cfg, err := repo.GetConfiguration(ctx, strings.TrimSpace(id))
		if err != nil {
			return err
		}
		changed, err := cfg.Publish(now)
		if err != nil {
			return err
		}
		published = cfg
		if !changed {
			return nil
		}
		if err := repo.UpdateConfiguration(ctx, cfg); err != nil {
			return err
		}
		event, err := domain.NewAuditEvent("configuration", cfg.ID, "published", actor, map[string]any{
			"channel":  cfg.Channel,
			"revision": cfg.Revision,
			"digest":   cfg.Digest,
		}, now)
		if err != nil {
			return err
		}
		return repo.AppendAudit(ctx, event)
	})
	if err != nil {
		return domain.Configuration{}, err
	}
	return published, nil
}

func (s *ConfigurationService) Get(ctx context.Context, id string) (domain.Configuration, error) {
	return s.repo.GetConfiguration(ctx, strings.TrimSpace(id))
}

func (s *ConfigurationService) List(ctx context.Context, channel string, state domain.ConfigurationState, page Page) ([]domain.Configuration, error) {
	page = page.normalized(200)
	if state != "" && state != domain.ConfigurationDraft && state != domain.ConfigurationPublished {
		return nil, domain.Validation("invalid_configuration_state", "configuration state filter is invalid", nil)
	}
	return s.repo.ListConfigurations(ctx, store.ConfigurationFilter{
		Channel: channel,
		State:   state,
		Limit:   page.Limit,
		Offset:  page.Offset,
	})
}
