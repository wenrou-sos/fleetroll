package httpapi

import (
	"net/http"
	"strings"

	"fleetroll/internal/service"
)

type queryHandler struct {
	service *service.QueryService
}

func (h queryHandler) drift(w http.ResponseWriter, r *http.Request) {
	includeGrace := strings.EqualFold(r.URL.Query().Get("include_grace"), "true")
	records, err := h.service.Drift(r.Context(), includeGrace)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, records)
}

func (h queryHandler) audit(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := parsePage(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	events, err := h.service.Audit(r.Context(), r.URL.Query().Get("category"),
		r.URL.Query().Get("subject_id"), service.Page{Limit: limit, Offset: offset})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, events)
}
