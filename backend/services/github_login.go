package services

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"middle-monitor/backend/models"
)

// GitHubIdentity is what a GitHub sign-in proves: the account and a verified email.
type GitHubIdentity struct {
	ID    int64
	Login string
	Name  string
	Email string
}

// Variables so tests can stand in for GitHub.
// GitHubHandoffTTL bounds how long the browser has to trade its one-time code.
const GitHubHandoffTTL = time.Minute

var (
	githubOAuthBase = "https://github.com"
	githubAPIBase   = "https://api.github.com"
	githubClient    = &http.Client{Timeout: 10 * time.Second}
)

func githubOAuthConfig() (clientID, secret, callback string) {
	return strings.TrimSpace(os.Getenv("GITHUB_CLIENT_ID")),
		strings.TrimSpace(os.Getenv("GITHUB_CLIENT_SECRET")),
		strings.TrimSpace(os.Getenv("GITHUB_CALLBACK_URL"))
}

// GitHubLoginConfigured reports whether the OAuth app is set up on this instance.
func GitHubLoginConfigured() bool {
	id, secret, callback := githubOAuthConfig()
	return id != "" && secret != "" && callback != ""
}

// GitHubCallbackSecure reports whether the callback is served over HTTPS.
func GitHubCallbackSecure() bool {
	_, _, callback := githubOAuthConfig()
	return strings.HasPrefix(callback, "https://")
}

// GitHubAuthorizeURL is where the browser goes to approve the sign-in.
func GitHubAuthorizeURL(state string) string {
	id, _, callback := githubOAuthConfig()
	q := url.Values{
		"client_id":    {id},
		"redirect_uri": {callback},
		"scope":        {"read:user user:email"},
		"state":        {state},
	}
	return githubOAuthBase + "/login/oauth/authorize?" + q.Encode()
}

// FetchGitHubIdentity trades a callback code for the account and its primary verified email.
func FetchGitHubIdentity(code string) (*GitHubIdentity, error) {
	token, err := exchangeGitHubCode(code)
	if err != nil {
		return nil, err
	}
	var user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	if err := githubGet(token, "/user", &user); err != nil {
		return nil, err
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := githubGet(token, "/user/emails", &emails); err != nil {
		return nil, err
	}
	identity := &GitHubIdentity{ID: user.ID, Login: user.Login, Name: strings.TrimSpace(user.Name)}
	for _, e := range emails {
		if e.Primary && e.Verified {
			identity.Email = strings.ToLower(strings.TrimSpace(e.Email))
		}
	}
	if identity.ID == 0 || identity.Email == "" {
		return nil, ErrGitHubEmailUnverified
	}
	return identity, nil
}

func exchangeGitHubCode(code string) (string, error) {
	id, secret, callback := githubOAuthConfig()
	form := url.Values{"client_id": {id}, "client_secret": {secret}, "code": {code}, "redirect_uri": {callback}}
	req, err := http.NewRequest(http.MethodPost, githubOAuthBase+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrGitHubExchange, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := githubClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrGitHubExchange, err)
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || body.AccessToken == "" {
		return "", ErrGitHubExchange
	}
	return body.AccessToken, nil
}

func githubGet(token, path string, out interface{}) error {
	req, err := http.NewRequest(http.MethodGet, githubAPIBase+path, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrGitHubAPI, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "MiddleMonitor")
	resp, err := githubClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrGitHubAPI, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ErrGitHubAPI
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("%w: %w", ErrGitHubAPI, err)
	}
	return nil
}

// SessionForUser starts a session for an account whose first factor is proven:
// a 2FA challenge when enrolled, otherwise tokens for the default organization.
func (s *AuthService) SessionForUser(userID int64) (*models.UserWithOrg, *models.AuthTokens, string, error) {
	var u models.User
	err := s.db.QueryRow(`
		SELECT id, organization_id, email, name, COALESCE(email_verified, false), COALESCE(totp_enabled, false), created_at, updated_at
		FROM users WHERE id = $1
	`, userID).Scan(&u.ID, &u.OrganizationID, &u.Email, &u.Name, &u.EmailVerified, &u.TOTPEnabled, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, nil, "", fmt.Errorf("%w: %w", ErrUserFind, err)
	}
	return s.startSession(&u)
}

// StoreGitHubHandoff keeps a one-time code that signs userID in when traded.
func (s *AuthService) StoreGitHubHandoff(userID int64, created bool, now time.Time) (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("%w: %w", ErrGitHubHandoff, err)
	}
	code := hex.EncodeToString(raw)
	if _, err := s.db.Exec(`DELETE FROM github_login_handoffs WHERE expires_at < $1`, now); err != nil {
		slog.Warn("github handoff cleanup failed", "error", err)
	}
	_, err := s.db.Exec(`INSERT INTO github_login_handoffs (code_hash, user_id, created, expires_at) VALUES ($1, $2, $3, $4)`,
		handoffHash(code), userID, created, now.Add(GitHubHandoffTTL))
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrGitHubHandoff, err)
	}
	return code, nil
}

// TakeGitHubHandoff redeems a code once, on whichever replica the browser reaches.
func (s *AuthService) TakeGitHubHandoff(code string, now time.Time) (userID int64, created bool, err error) {
	var expires time.Time
	err = s.db.QueryRow(`DELETE FROM github_login_handoffs WHERE code_hash = $1 RETURNING user_id, created, expires_at`,
		handoffHash(code)).Scan(&userID, &created, &expires)
	if err == sql.ErrNoRows || (err == nil && now.After(expires)) {
		return 0, false, ErrGitHubHandoffUnknown
	} else if err != nil {
		return 0, false, fmt.Errorf("%w: %w", ErrGitHubHandoff, err)
	}
	return userID, created, nil
}

// A leaked database row must not be redeemable: only the code's hash is stored.
func handoffHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// GitHubAccount finds the account for a GitHub identity, linking or creating it.
// created is true when a new account and organization were made for it.
func (s *AuthService) GitHubAccount(identity *GitHubIdentity) (userID int64, created bool, err error) {
	err = s.db.QueryRow(`SELECT id FROM users WHERE github_id = $1`, identity.ID).Scan(&userID)
	if err == nil {
		return userID, false, nil
	} else if err != sql.ErrNoRows {
		return 0, false, fmt.Errorf("%w: %w", ErrUserFind, err)
	}

	var verified bool
	err = s.db.QueryRow(`SELECT id, COALESCE(email_verified, false) FROM users WHERE email = $1`, identity.Email).Scan(&userID, &verified)
	switch {
	case err == sql.ErrNoRows:
		userID, err = s.createGitHubUser(identity)
		return userID, err == nil, err
	case err != nil:
		return 0, false, fmt.Errorf("%w: %w", ErrUserFind, err)
	case !verified:
		// Whoever registered this address never proved it: linking would hand
		// them the GitHub owner's sign-in.
		return 0, false, ErrGitHubEmailTaken
	}
	if _, err := s.db.Exec(`UPDATE users SET github_id = $1 WHERE id = $2`, identity.ID, userID); err != nil {
		return 0, false, fmt.Errorf("%w: %w", ErrGitHubLink, err)
	}
	return userID, false, nil
}

// createGitHubUser registers like the signup form; GitHub already verified the email.
func (s *AuthService) createGitHubUser(identity *GitHubIdentity) (int64, error) {
	name := identity.Name
	if name == "" {
		name = identity.Login
	}
	// Nobody knows this password; the forgotten-password flow can set one.
	password := "Gh9" + generateRandomString(40)
	created, _, err := s.Register(models.RegisterRequest{
		Email:            identity.Email,
		Password:         password,
		Name:             name,
		OrganizationName: name,
		OrganizationSlug: "team-" + generateRandomString(6),
	})
	if err != nil {
		return 0, err
	}
	if _, err := s.db.Exec(`UPDATE users SET email_verified = true, github_id = $1 WHERE id = $2`, identity.ID, created.User.ID); err != nil {
		return 0, fmt.Errorf("%w: %w", ErrGitHubLink, err)
	}
	return created.User.ID, nil
}
