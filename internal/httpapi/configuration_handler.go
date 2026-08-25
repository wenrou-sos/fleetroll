package httpapi

import (
	"encoding/json"
	"net/http"

	"fleetroll/internal/domain"
	"fleetroll/internal/service"
)

type configurationHandler struct {
	service      *service.ConfigurationService
	maxBodyBytes int64
}

type configurationRequest struct {
	Channel     string          `json:"channel"`
	Description string          `json:"description"`
	Document    json.RawMessage `json:"document"`
}

type updateConfigurationRequest struct {
	Description string          `json:"description"`
	Document    json.RawMessage `json:"document"`
}

func (h configurationHandler) collection(w http.ResponseWriter, r *http.Request) {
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

func (h configurationHandler) create(w http.ResponseWriter, r *http.Request) {
	var request configurationRequest
	if err := decodeJSON(w, r, h.maxBodyBytes, &request); err != nil {
		writeError(w, r, err)
		return
	}
	created, err := h.service.Create(r.Context(), service.CreateConfigurationInput{
		Channel: request.Channel, Description: request.Description, Document: request.Document, Actor: actor(r),
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeData(w, http.StatusCreated, created)
}

func (h configurationHandler) update(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, err)
		return
	}
	var request updateConfigurationRequest
	if err := decodeJSON(w, r, h.maxBodyBytes, &request); err != nil {
		writeError(w, r, err)
		return
	}
	updated, err := h.service.Update(r.Context(), id, service.UpdateConfigurationInput{
		Description: request.Description, Document: request.Document, Actor: actor(r),
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, updated)
}

func (h configurationHandler) publish(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, err)
		return
	}
	published, err := h.service.Publish(r.Context(), id, actor(r))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, published)
}

func (h configurationHandler) get(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, err)
		return
	}
	cfg, err := h.service.Get(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, cfg)
}

func (h configurationHandler) list(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := parsePage(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	items, err := h.service.List(r.Context(), r.URL.Query().Get("channel"),
		domain.ConfigurationState(r.URL.Query().Get("state")), service.Page{Limit: limit, Offset: offset})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, items)
}
