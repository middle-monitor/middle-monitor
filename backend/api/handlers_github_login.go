package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"middle-monitor/backend/services"
)

const (
	githubStateCookie = "mm_github_state"
	githubCookiePath  = "/api/v1/auth/github"
)

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// handleGitHubStart sends the browser to GitHub with a state bound to this browser.
func handleGitHubStart() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !services.GitHubLoginConfigured() {
			respondError(w, http.StatusNotFound, ErrGitHubLoginDisabled)
			return
		}
		state := randomHex(32)
		http.SetCookie(w, &http.Cookie{
			Name:     githubStateCookie,
			Value:    state,
			Path:     githubCookiePath,
			MaxAge:   600,
			HttpOnly: true,
			Secure:   services.GitHubCallbackSecure(),
			SameSite: http.SameSiteLaxMode,
		})
		http.Redirect(w, r, services.GitHubAuthorizeURL(state), http.StatusFound)
	}
}

// handleGitHubCallback signs the GitHub account in and hands the session to the app.
func handleGitHubCallback(authService *services.AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fail := func(reason string) {
			http.Redirect(w, r, frontendBaseURL()+"/login?github_error="+reason, http.StatusFound)
		}
		cookie, err := r.Cookie(githubStateCookie)
		http.SetCookie(w, &http.Cookie{Name: githubStateCookie, Path: githubCookiePath, MaxAge: -1})
		q := r.URL.Query()
		if q.Get("error") != "" {
			fail("denied")
			return
		}
		// The state proves this browser started the sign-in, not a link someone sent it.
		if err != nil || cookie.Value == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(q.Get("state"))) != 1 {
			fail("state")
			return
		}

		identity, err := services.FetchGitHubIdentity(q.Get("code"))
		if err != nil {
			slog.Warn("github identity fetch failed", "error", err)
			if errors.Is(err, services.ErrGitHubEmailUnverified) {
				fail("email")
			} else {
				fail("failed")
			}
			return
		}
		userID, created, err := authService.GitHubAccount(identity)
		if err != nil {
			slog.Warn("github login failed", "github_id", identity.ID, "error", err)
			if errors.Is(err, services.ErrGitHubEmailTaken) {
				fail("taken")
			} else {
				fail("failed")
			}
			return
		}
		if created {
			sendGitHubWelcome(authService, userID)
		}
		// The session itself is minted when the browser trades the code, on
		// whichever replica it reaches: only the user to sign in is stored.
		code, err := authService.StoreGitHubHandoff(userID, created, time.Now())
		if err != nil {
			slog.Error("github handoff store failed", "user_id", userID, "error", err)
			fail("failed")
			return
		}
		http.Redirect(w, r, frontendBaseURL()+"/auth/github?code="+url.QueryEscape(code), http.StatusFound)
	}
}

func sendGitHubWelcome(authService *services.AuthService, userID int64) {
	user, err := authService.GetUserByID(userID)
	if err != nil {
		slog.Error("welcome email skipped", "user_id", userID, "error", err)
		return
	}
	go func() {
		if err := services.SendWelcomeEmail(user.User.Email, user.User.Name, user.Organization.Name); err != nil {
			slog.Error("welcome email failed", "user_id", userID, "error", err)
		}
	}()
}

// handleGitHubExchange trades the one-time handoff code for the session.
func handleGitHubExchange(authService *services.AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Code string `json:"code"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			respondError(w, http.StatusBadRequest, ErrRequestBodyInvalid)
			return
		}
		userID, created, err := authService.TakeGitHubHandoff(req.Code, time.Now())
		if errors.Is(err, services.ErrGitHubHandoffUnknown) {
			respondError(w, http.StatusBadRequest, ErrGitHubHandoffInvalid)
			return
		} else if err != nil {
			respondError(w, http.StatusInternalServerError, err)
			return
		}
		user, tokens, mfaChallenge, err := authService.SessionForUser(userID)
		if err != nil {
			respondError(w, http.StatusInternalServerError, err)
			return
		}
		body := map[string]interface{}{"created": created}
		if mfaChallenge != "" {
			body["mfa_required"] = true
			body["mfa_token"] = mfaChallenge
		} else {
			body["user"] = user
			body["tokens"] = tokens
			slog.Info("github login", "user_id", userID, "created", created)
		}
		respondJSON(w, body)
	}
}
