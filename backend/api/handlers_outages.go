package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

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
