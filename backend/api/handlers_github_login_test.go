package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func configureGitHub(t *testing.T) {
	t.Helper()
	t.Setenv("GITHUB_CLIENT_ID", "id")
	t.Setenv("GITHUB_CLIENT_SECRET", "s3cret")
	t.Setenv("GITHUB_CALLBACK_URL", "https://api.example.com/api/v1/auth/github/callback")
	t.Setenv("FRONTEND_URL", "https://app.example.com")
}

// Self-hosted instances without an OAuth app must not send people to GitHub.
func TestGitHubStartIsOffWithoutConfiguration(t *testing.T) {
	t.Setenv("GITHUB_CLIENT_ID", "")
	rec := httptest.NewRecorder()
	handleGitHubStart()(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/start", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestGitHubStartBindsTheStateToTheBrowser(t *testing.T) {
	configureGitHub(t)
	rec := httptest.NewRecorder()
	handleGitHubStart()(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/start", nil))
	loc := rec.Header().Get("Location")
	cookies := rec.Result().Cookies()
	if rec.Code != http.StatusFound || len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure {
		t.Fatalf("status=%d cookies=%+v", rec.Code, cookies)
	}
	if !strings.HasPrefix(loc, "https://github.com/login/oauth/authorize?") || !strings.Contains(loc, "state="+cookies[0].Value) {
		t.Fatalf("redirect = %s", loc)
	}
}

// Without the cookie check, a link carrying someone else's code would sign the
// victim's browser into the attacker's account (login CSRF).
func TestGitHubCallbackRefusesAStateFromAnotherBrowser(t *testing.T) {
	configureGitHub(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/callback?code=abc&state=attacker", nil)
	req.AddCookie(&http.Cookie{Name: githubStateCookie, Value: "victim"})
	rec := httptest.NewRecorder()
	handleGitHubCallback(nil)(rec, req)
	if loc := rec.Header().Get("Location"); loc != "https://app.example.com/login?github_error=state" {
		t.Fatalf("redirect = %s", loc)
	}
}

// The handoff code stands in for the session tokens: replaying it must not
// open a second session.
func TestGitHubHandoffCodeWorksOnce(t *testing.T) {
	code := storeGitHubHandoff(map[string]interface{}{"tokens": "t"}, time.Now())
	exchange := func() int {
		rec := httptest.NewRecorder()
		body := bytes.NewBufferString(`{"code":"` + code + `"}`)
		handleGitHubExchange()(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/github/exchange", body))
		return rec.Code
	}
	if got := exchange(); got != http.StatusOK {
		t.Fatalf("first exchange = %d, want 200", got)
	}
	if got := exchange(); got != http.StatusBadRequest {
		t.Fatalf("replayed exchange = %d, want 400", got)
	}
}

func TestGitHubHandoffCodeExpires(t *testing.T) {
	code := storeGitHubHandoff(map[string]interface{}{"tokens": "t"}, time.Now().Add(-2*githubHandoffTTL))
	if _, ok := takeGitHubHandoff(code, time.Now()); ok {
		t.Fatal("an expired handoff code still returned the session")
	}
}
