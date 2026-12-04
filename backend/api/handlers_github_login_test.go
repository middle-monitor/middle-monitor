package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
