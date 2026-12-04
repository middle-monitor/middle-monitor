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
	"sync"
	"time"

	"middle-monitor/backend/services"
)

const (
	githubStateCookie = "mm_github_state"
	githubCookiePath  = "/api/v1/auth/github"
	// The browser trades the handoff code right after the redirect.
	githubHandoffTTL = time.Minute
)

// Session answers waiting for the browser, keyed by a one-time code: tokens never
// travel in a URL, where history and logs would keep them.
var githubHandoffs = struct {
	sync.Mutex
	byCode map[string]githubHandoff
}{byCode: map[string]githubHandoff{}}

type githubHandoff struct {
	body    map[string]interface{}
	expires time.Time
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func storeGitHubHandoff(body map[string]interface{}, now time.Time) string {
	code := randomHex(24)
	githubHandoffs.Lock()
	defer githubHandoffs.Unlock()
	for c, h := range githubHandoffs.byCode {
		if now.After(h.expires) {
			delete(githubHandoffs.byCode, c)
		}
	}
	githubHandoffs.byCode[code] = githubHandoff{body: body, expires: now.Add(githubHandoffTTL)}
	return code
}

func takeGitHubHandoff(code string, now time.Time) (map[string]interface{}, bool) {
	githubHandoffs.Lock()
	defer githubHandoffs.Unlock()
	h, ok := githubHandoffs.byCode[code]
	delete(githubHandoffs.byCode, code)
	if !ok || now.After(h.expires) {
		return nil, false
	}
	return h.body, true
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
		user, tokens, mfaChallenge, created, err := authService.LoginWithGitHub(identity)
		if err != nil {
			slog.Warn("github login failed", "github_id", identity.ID, "error", err)
			if errors.Is(err, services.ErrGitHubEmailTaken) {
				fail("taken")
			} else {
				fail("failed")
			}
			return
		}

		body := map[string]interface{}{"created": created}
		if mfaChallenge != "" {
			body["mfa_required"] = true
			body["mfa_token"] = mfaChallenge
		} else {
			body["user"] = user
			body["tokens"] = tokens
			slog.Info("github login", "user_id", user.User.ID, "created", created)
		}
		if created {
			go func() {
				if err := services.SendWelcomeEmail(user.User.Email, user.User.Name, user.Organization.Name); err != nil {
					slog.Error("welcome email failed", "user_id", user.User.ID, "error", err)
				}
			}()
		}
		code := storeGitHubHandoff(body, time.Now())
		http.Redirect(w, r, frontendBaseURL()+"/auth/github?code="+url.QueryEscape(code), http.StatusFound)
	}
}

// handleGitHubExchange trades the one-time handoff code for the session.
func handleGitHubExchange() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Code string `json:"code"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			respondError(w, http.StatusBadRequest, ErrRequestBodyInvalid)
			return
		}
		body, ok := takeGitHubHandoff(req.Code, time.Now())
		if !ok {
			respondError(w, http.StatusBadRequest, ErrGitHubHandoffInvalid)
			return
		}
		respondJSON(w, body)
	}
}
