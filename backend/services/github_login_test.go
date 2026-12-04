package services

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fakeGitHub answers the token exchange and the two API reads with the given emails JSON.
func fakeGitHub(t *testing.T, emails string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("code") != "good-code" || r.FormValue("client_secret") != "s3cret" {
			_, _ = w.Write([]byte(`{"error":"bad_verification_code"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"gho_test"}`))
	})
	mux.HandleFunc("/user", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":4242,"login":"octo","name":"Octo Cat"}`))
	})
	mux.HandleFunc("/user/emails", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(emails))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	oauth, api := githubOAuthBase, githubAPIBase
	githubOAuthBase, githubAPIBase = srv.URL, srv.URL
	t.Cleanup(func() { githubOAuthBase, githubAPIBase = oauth, api })
	t.Setenv("GITHUB_CLIENT_ID", "id")
	t.Setenv("GITHUB_CLIENT_SECRET", "s3cret")
	t.Setenv("GITHUB_CALLBACK_URL", "https://api.example.com/api/v1/auth/github/callback")
}

// The email decides which account the GitHub user lands in, so only an address
// GitHub verified, and the one they marked primary, may be used.
func TestFetchGitHubIdentityUsesThePrimaryVerifiedEmail(t *testing.T) {
	fakeGitHub(t, `[{"email":"old@example.com","primary":false,"verified":true},{"email":"Octo@Example.com","primary":true,"verified":true}]`)
	id, err := FetchGitHubIdentity("good-code")
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if id.ID != 4242 || id.Email != "octo@example.com" || id.Name != "Octo Cat" {
		t.Fatalf("identity = %+v", id)
	}
}

func TestFetchGitHubIdentityRefusesAnUnverifiedPrimaryEmail(t *testing.T) {
	fakeGitHub(t, `[{"email":"octo@example.com","primary":true,"verified":false},{"email":"other@example.com","primary":false,"verified":true}]`)
	if _, err := FetchGitHubIdentity("good-code"); !errors.Is(err, ErrGitHubEmailUnverified) {
		t.Fatalf("err = %v, want ErrGitHubEmailUnverified", err)
	}
}

func TestFetchGitHubIdentityRejectsABadCode(t *testing.T) {
	fakeGitHub(t, `[]`)
	if _, err := FetchGitHubIdentity("forged"); !errors.Is(err, ErrGitHubExchange) {
		t.Fatalf("err = %v, want ErrGitHubExchange", err)
	}
}
