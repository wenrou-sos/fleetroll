package httpapi

import (
	"net/http"
	"time"

	"fleetroll/internal/domain"
	"fleetroll/internal/service"
)

type deviceHandler struct {
	service      *service.DeviceService
	maxBodyBytes int64
}

type registerDeviceRequest struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels"`
}

type reportDeviceRequest struct {
	Sequence         uint64             `json:"sequence"`
	ReportedRevision string             `json:"reported_revision"`
	Health           domain.HealthState `json:"health"`
	Message          string             `json:"message"`
	ReportedAt       *time.Time         `json:"reported_at,omitempty"`
}

func (h deviceHandler) collection(w http.ResponseWriter, r *http.Request) {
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

func (h deviceHandler) create(w http.ResponseWriter, r *http.Request) {
	var request registerDeviceRequest
	if err := decodeJSON(w, r, h.maxBodyBytes, &request); err != nil {
		writeError(w, r, err)
		return
	}
	device, err := h.service.Register(r.Context(), service.RegisterDeviceInput{
		ID: request.ID, Name: request.Name, Labels: request.Labels, Actor: actor(r),
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeData(w, http.StatusCreated, device)
}

func (h deviceHandler) list(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := parsePage(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	devices, err := h.service.List(r.Context(), domain.DeviceStatus(r.URL.Query().Get("status")), service.Page{Limit: limit, Offset: offset})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, devices)
}

func (h deviceHandler) get(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, err)
		return
	}
	device, err := h.service.Get(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, device)
}

func (h deviceHandler) report(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, err)
		return
	}
	var request reportDeviceRequest
	if err := decodeJSON(w, r, h.maxBodyBytes, &request); err != nil {
		writeError(w, r, err)
		return
	}
	reportedAt := time.Time{}
	if request.ReportedAt != nil {
		reportedAt = *request.ReportedAt
	}
	result, err := h.service.Report(r.Context(), id, service.ReportDeviceInput{
		Sequence: request.Sequence, ReportedRevision: request.ReportedRevision,
		Health: request.Health, Message: request.Message, ReportedAt: reportedAt, Actor: actor(r),
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, result)
}
