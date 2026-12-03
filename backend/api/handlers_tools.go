package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"middle-monitor/backend/services"
)

type siteCheckRequest struct {
	URL string `json:"url"`
}

// handleSiteCheck runs the public "is it down?" tool: one GET from our servers.
func handleSiteCheck() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		var req siteCheckRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			respondError(w, http.StatusBadRequest, ErrRequestBodyInvalid)
			return
		}
		result, err := services.CheckSite(req.URL)
		switch {
		case errors.Is(err, services.ErrSiteCheckURLInvalid), errors.Is(err, services.ErrSiteCheckPrivate):
			respondError(w, http.StatusBadRequest, err)
		case errors.Is(err, services.ErrSiteCheckBusy):
			respondError(w, http.StatusTooManyRequests, err)
		case err != nil:
			respondError(w, http.StatusInternalServerError, err)
		default:
			respondJSON(w, result)
		}
	}
}
