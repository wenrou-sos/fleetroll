package httpapi

import (
	"net/http"
	"strings"
	"time"

	"fleetroll/internal/domain"
	"fleetroll/internal/service"
)

type rolloutHandler struct {
	service      *service.RolloutService
	maxBodyBytes int64
}

type createRolloutRequest struct {
	Name            string              `json:"name"`
	ConfigurationID string              `json:"configuration_id"`
	Selector        map[string]string   `json:"selector"`
	WavePercentages []int               `json:"wave_percentages"`
	Policy          healthPolicyRequest `json:"policy"`
}

type healthPolicyRequest struct {
	MinimumHealthyPercent float64 `json:"minimum_healthy_percent"`
	MinimumReportPercent  float64 `json:"minimum_report_percent"`
	ObservationWindow     string  `json:"observation_window"`
	WaveTimeout           string  `json:"wave_timeout"`
	DriftGracePeriod      string  `json:"drift_grace_period"`
}

type pauseRolloutRequest struct {
	Reason string `json:"reason"`
}

func (h rolloutHandler) collection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.list(w, r)
	case http.MethodPost:
		h.create(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, r, domain.Validation("method_not_allowed", "method is not allowed", nil))
	}
}

func (h rolloutHandler) create(w http.ResponseWriter, r *http.Request) {
	var request createRolloutRequest
	if err := decodeJSON(w, r, h.maxBodyBytes, &request); err != nil {
		writeError(w, r, err)
		return
	}
	policy, err := request.Policy.domainPolicy()
	if err != nil {
		writeError(w, r, err)
		return
	}
	rollout, err := h.service.Create(r.Context(), service.CreateRolloutInput{
		Name: request.Name, ConfigurationID: request.ConfigurationID, Selector: request.Selector,
		WavePercentages: request.WavePercentages, Policy: policy, Actor: actor(r),
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeData(w, http.StatusCreated, rollout)
}

func (p healthPolicyRequest) domainPolicy() (domain.HealthPolicy, error) {
	if p == (healthPolicyRequest{}) {
		return domain.DefaultHealthPolicy(), nil
	}
	observation, err := time.ParseDuration(p.ObservationWindow)
	if err != nil {
		return domain.HealthPolicy{}, domain.Validation("invalid_observation_window", "observation window is invalid", nil)
	}
	timeout, err := time.ParseDuration(p.WaveTimeout)
	if err != nil {
		return domain.HealthPolicy{}, domain.Validation("invalid_wave_timeout", "wave timeout is invalid", nil)
	}
	grace, err := time.ParseDuration(p.DriftGracePeriod)
	if err != nil {
		return domain.HealthPolicy{}, domain.Validation("invalid_drift_grace_period", "drift grace period is invalid", nil)
	}
	policy := domain.HealthPolicy{
		MinimumHealthyPercent: p.MinimumHealthyPercent,
		MinimumReportPercent:  p.MinimumReportPercent,
		ObservationWindow:     observation,
		WaveTimeout:           timeout,
		DriftGracePeriod:      grace,
	}
	return policy, policy.Validate()
}

func (h rolloutHandler) list(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := parsePage(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var states []domain.RolloutState
	if value := strings.TrimSpace(r.URL.Query().Get("state")); value != "" {
		for _, state := range strings.Split(value, ",") {
			states = append(states, domain.RolloutState(strings.TrimSpace(state)))
		}
	}
	items, err := h.service.List(r.Context(), states, service.Page{Limit: limit, Offset: offset})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, items)
}

func (h rolloutHandler) get(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, err)
		return
	}
	detail, err := h.service.Get(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, detail)
}

func (h rolloutHandler) transition(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "id")
		if err != nil {
			writeError(w, r, err)
			return
		}
		switch action {
		case "start":
			value, err := h.service.Start(r.Context(), id, actor(r))
			if err != nil {
				writeError(w, r, err)
				return
			}
			writeData(w, http.StatusOK, value)
		case "pause":
			var request pauseRolloutRequest
			if err := decodeJSON(w, r, h.maxBodyBytes, &request); err != nil {
				writeError(w, r, err)
				return
			}
			value, err := h.service.Pause(r.Context(), id, request.Reason, actor(r))
			if err != nil {
				writeError(w, r, err)
				return
			}
			writeData(w, http.StatusOK, value)
		case "resume":
			value, err := h.service.Resume(r.Context(), id, actor(r))
			if err != nil {
				writeError(w, r, err)
				return
			}
			writeData(w, http.StatusOK, value)
		case "rollback":
			value, err := h.service.Rollback(r.Context(), id, actor(r))
			if err != nil {
				writeError(w, r, err)
				return
			}
			writeData(w, http.StatusOK, value)
		case "cancel":
			value, err := h.service.Cancel(r.Context(), id, actor(r))
			if err != nil {
				writeError(w, r, err)
				return
			}
			writeData(w, http.StatusOK, value)
		default:
			writeError(w, r, domain.NotFound("action", action))
		}
	}
}
