package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	neturl "net/url"
	"time"

	"github.com/gorilla/mux"

	"middle-monitor/backend/services"
)

// The same site in the same tone is served from the last roast for a while:
// refreshing the page must not hit the site, or the LLM, again.
const roastReuseWindow = 10 * time.Minute

type roastRequest struct {
	URL    string `json:"url"`
	Polite bool   `json:"polite"`
}

type roastWatchRequest struct {
	Email string `json:"email"`
}

type roastTokenRequest struct {
	Token string `json:"token"`
}

func hostOfURL(raw string) string {
	if u, err := neturl.Parse(raw); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return raw
}

// roastEnabled answers 404 when Uptime Roast is off on this instance.
func roastEnabled(w http.ResponseWriter) bool {
	if !services.RoastEnabled() {
		respondError(w, http.StatusNotFound, services.ErrRoastNotFound)
		return false
	}
	return true
}

// handleCreateRoast checks a public site, scores it and roasts it.
func handleCreateRoast(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !roastEnabled(w) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		var req roastRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			respondError(w, http.StatusBadRequest, ErrRequestBodyInvalid)
			return
		}
		target, err := services.NormalizeSiteURL(req.URL)
		if err != nil {
			respondError(w, http.StatusBadRequest, err)
			return
		}
		if recent, err := services.RecentRoast(db, target, req.Polite, time.Now().Add(-roastReuseWindow)); err == nil {
			respondJSON(w, recent)
			return
		} else if !errors.Is(err, services.ErrRoastNotFound) {
			respondError(w, http.StatusInternalServerError, err)
			return
		}
		facts, err := services.RunRoastChecks(r.Context(), req.URL)
		switch {
		case errors.Is(err, services.ErrSiteCheckURLInvalid), errors.Is(err, services.ErrSiteCheckPrivate):
			respondError(w, http.StatusBadRequest, err)
			return
		case errors.Is(err, services.ErrSiteCheckBusy):
			respondError(w, http.StatusTooManyRequests, err)
			return
		case err != nil:
			respondError(w, http.StatusInternalServerError, err)
			return
		}
		score, parts := services.ScoreRoast(*facts)
		roast := &services.Roast{Kind: services.RoastKindInstant, URL: facts.URL, Score: score, Parts: parts, Facts: facts, Polite: req.Polite}
		roast.Text = writeRoastText(r.Context(), roast)
		if err := services.SaveRoast(db, roast); err != nil {
			respondError(w, http.StatusInternalServerError, err)
			return
		}
		respondJSON(w, roast)
	}
}

// handleGetRoast reads a shared roast; a weekly roast gets its text on first read.
func handleGetRoast(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !roastEnabled(w) {
			return
		}
		roast, err := services.GetRoast(db, mux.Vars(r)["id"])
		if errors.Is(err, services.ErrRoastNotFound) {
			respondError(w, http.StatusNotFound, err)
			return
		}
		if err != nil {
			respondError(w, http.StatusInternalServerError, err)
			return
		}
		if roast.Text == "" {
			if roast.Text, err = services.SetRoastText(db, roast.PublicID, writeRoastText(r.Context(), roast)); err != nil {
				respondError(w, http.StatusInternalServerError, err)
				return
			}
		}
		respondJSON(w, roast)
	}
}

// handleRoastWatch asks for an email confirmation before watching the roasted site for a week.
func handleRoastWatch(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !roastEnabled(w) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		var req roastWatchRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			respondError(w, http.StatusBadRequest, ErrRequestBodyInvalid)
			return
		}
		watch, err := services.RequestRoastWatch(db, mux.Vars(r)["id"], req.Email)
		switch {
		case errors.Is(err, services.ErrInvalidEmail):
			respondError(w, http.StatusBadRequest, err)
			return
		case errors.Is(err, services.ErrRoastNotFound):
			respondError(w, http.StatusNotFound, err)
			return
		case errors.Is(err, services.ErrRoastWatchFull):
			respondError(w, http.StatusServiceUnavailable, err)
			return
		case err != nil:
			respondError(w, http.StatusInternalServerError, err)
			return
		}
		// Sent in the background: a slow SMTP must not tell a known address apart.
		if watch.SendConfirmation {
			go func() {
				if err := services.SendRoastWatchConfirmationEmail(watch.Email, watch.Token, watch.URL); err != nil {
					slog.Error("roast confirmation not sent", "error", err)
					if err := services.ReleaseRoastWatchConfirmation(db, watch.Token); err != nil {
						slog.Error("roast confirmation claim not released", "error", err)
					}
				}
			}()
		}
		respondJSON(w, map[string]string{"status": "pending"})
	}
}

func handleRoastWatchConfirm(db *sql.DB) http.HandlerFunc {
	return roastTokenHandler(db, services.ConfirmRoastWatch, "watching")
}

func handleRoastWatchUnsubscribe(db *sql.DB) http.HandlerFunc {
	return roastTokenHandler(db, services.UnsubscribeRoastWatch, "unsubscribed")
}

// roastTokenHandler runs an email link action (confirm, unsubscribe) on the token it carries.
func roastTokenHandler(db *sql.DB, action func(*sql.DB, string) error, done string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !roastEnabled(w) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		var req roastTokenRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			respondError(w, http.StatusBadRequest, ErrRequestBodyInvalid)
			return
		}
		err := action(db, req.Token)
		if errors.Is(err, services.ErrRoastWatchNotFound) {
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
