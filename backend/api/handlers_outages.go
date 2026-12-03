package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"middle-monitor/backend/services"
)

type outageSubscribeRequest struct {
	Email string `json:"email"`
}

type outageTokenRequest struct {
	Token string `json:"token"`
}

// handleOutageSubscribe answers the same for a new, known or suppressed address,
// so the form cannot be used to learn who subscribed.
func handleOutageSubscribe(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		var req outageSubscribeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			respondError(w, http.StatusBadRequest, ErrRequestBodyInvalid)
			return
		}
		sub, err := services.SubscribeToOutages(db, req.Email)
		if errors.Is(err, services.ErrInvalidEmail) {
			respondError(w, http.StatusBadRequest, err)
			return
		}
		if err != nil {
			respondError(w, http.StatusInternalServerError, err)
			return
		}
		// Sent in the background: a slow SMTP must not tell a known address apart.
		// A failed send gives the claim back, so a retry is not throttled for nothing.
		if sub.SendConfirmation {
			go func() {
				if err := services.SendOutageConfirmationEmail(sub.Email, sub.Token); err != nil {
					slog.Error("outage confirmation not sent", "error", err)
					if err := services.ReleaseOutageConfirmation(db, sub.Email); err != nil {
						slog.Error("outage confirmation claim not released", "error", err)
					}
				}
			}()
		}
		respondJSON(w, map[string]string{"status": "pending"})
	}
}

func handleOutageConfirm(db *sql.DB) http.HandlerFunc {
	return outageTokenHandler(db, services.ConfirmOutageSubscription, "confirmed")
}

func handleOutageUnsubscribe(db *sql.DB) http.HandlerFunc {
	return outageTokenHandler(db, services.UnsubscribeFromOutages, "unsubscribed")
}

// outageTokenHandler runs a link action (confirm, unsubscribe) on the token it carries.
func outageTokenHandler(db *sql.DB, action func(*sql.DB, string) error, done string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		var req outageTokenRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			respondError(w, http.StatusBadRequest, ErrRequestBodyInvalid)
			return
		}
		err := action(db, req.Token)
		if errors.Is(err, services.ErrOutageSubscriptionNotFound) {
			respondError(w, http.StatusNotFound, err)
			return
		}
		if err != nil {
			respondError(w, http.StatusInternalServerError, err)
			return
		}
		respondJSON(w, map[string]string{"status": done})
	}
}

// The public page polls every minute: one query per minute however many visitors.
const outagesStatusCacheFor = time.Minute

// handleOutagesStatus serves the public tracker timelines from a one-minute cache.
func handleOutagesStatus(db *sql.DB) http.HandlerFunc {
	var mu sync.Mutex
	var cached *services.PublicOutages
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if cached == nil || time.Since(cached.GeneratedAt) >= outagesStatusCacheFor {
			fresh, err := services.GetPublicOutages(db, time.Now().UTC())
			// A failed refresh keeps the last snapshot: its generated_at tells its age.
			if err != nil {
				slog.Error("public outages refresh failed", "error", err)
			} else {
				cached = fresh
			}
		}
		snap := cached
		mu.Unlock()
		if snap == nil {
			respondError(w, http.StatusInternalServerError, services.ErrOutagesUnavailable)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=60")
		respondJSON(w, snap)
	}
}
