package api

import (
	"errors"
	"testing"

	"middle-monitor/backend/models"
	"middle-monitor/backend/services"
)

func githubAuthService(t *testing.T) (*services.AuthService, func(query string, args ...interface{}) int) {
	t.Helper()
	t.Setenv("JWT_SECRET", "integration-test-secret-at-least-32-chars")
	db := platformAdminIntegrationDB(t)
	count := func(query string, args ...interface{}) int { return countRows(t, db, query, args...) }
	return services.NewAuthService(db), count
}

// A first GitHub sign-in is a signup: a verified account with its own trial org.
// The next one must land in that same account, not make another.
func TestIntegrationGitHubSignInCreatesThenReusesTheAccount(t *testing.T) {
	auth, count := githubAuthService(t)
	identity := &services.GitHubIdentity{ID: 77, Login: "octo", Email: "octo@example.com"}

	first, tokens, _, created, err := auth.LoginWithGitHub(identity)
	if err != nil || !created || tokens == nil {
		t.Fatalf("first sign-in: created=%v tokens=%v err=%v", created, tokens != nil, err)
	}
	if !first.User.EmailVerified || first.Organization.TrialEndsAt == nil {
		t.Fatalf("new account: verified=%v trial=%v", first.User.EmailVerified, first.Organization.TrialEndsAt)
	}

	identity.Email = "renamed@example.com" // GitHub email changed since: the id still finds them
	again, _, _, created, err := auth.LoginWithGitHub(identity)
	if err != nil || created || again.User.ID != first.User.ID {
		t.Fatalf("second sign-in: user=%v created=%v err=%v", again, created, err)
	}
	if n := count(`SELECT count(*) FROM organizations`); n != 1 {
		t.Fatalf("organizations = %d, want 1", n)
	}
}

// An address someone proved by email is theirs: GitHub with the same verified
// address signs into it instead of creating a second account.
func TestIntegrationGitHubSignInLinksAVerifiedAccount(t *testing.T) {
	auth, count := githubAuthService(t)
	owner, _, err := auth.Register(registerRequest("dev@example.com"))
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	markVerified(t, count, owner.User.ID)

	user, _, _, created, err := auth.LoginWithGitHub(&services.GitHubIdentity{ID: 88, Login: "dev", Email: "dev@example.com"})
	if err != nil || created || user.User.ID != owner.User.ID {
		t.Fatalf("link: user=%v created=%v err=%v", user, created, err)
	}
	if n := count(`SELECT count(*) FROM users WHERE id = $1 AND github_id = 88`, owner.User.ID); n != 1 {
		t.Fatal("github id not linked to the existing account")
	}
}

// Signup does not prove the address: linking an unverified account would let
// whoever registered it read the GitHub owner's data with their own password.
func TestIntegrationGitHubSignInRefusesAnUnverifiedAccount(t *testing.T) {
	auth, count := githubAuthService(t)
	squatter, _, err := auth.Register(registerRequest("victim@example.com"))
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	_, tokens, _, _, err := auth.LoginWithGitHub(&services.GitHubIdentity{ID: 99, Login: "victim", Email: "victim@example.com"})
	if !errors.Is(err, services.ErrGitHubEmailTaken) || tokens != nil {
		t.Fatalf("err = %v tokens = %v, want ErrGitHubEmailTaken and no session", err, tokens != nil)
	}
	if n := count(`SELECT count(*) FROM users WHERE id = $1 AND github_id IS NOT NULL`, squatter.User.ID); n != 0 {
		t.Fatal("unverified account was linked to the GitHub identity")
	}
}

func registerRequest(email string) models.RegisterRequest {
	return models.RegisterRequest{Email: email, Password: "Passw0rdOk", Name: "Dev", OrganizationName: "Dev"}
}

func markVerified(t *testing.T, count func(string, ...interface{}) int, userID int64) {
	t.Helper()
	// count runs any statement through QueryRow; RETURNING keeps it a one-row read.
	if count(`WITH u AS (UPDATE users SET email_verified = true WHERE id = $1 RETURNING 1) SELECT count(*) FROM u`, userID) != 1 {
		t.Fatal("verify user")
	}
}
