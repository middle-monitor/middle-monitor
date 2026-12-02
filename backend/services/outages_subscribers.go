package services

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// A second confirmation email for one address waits this long: the public form
// must not become a way to flood someone's inbox.
const outageConfirmResendAfter = 10 * time.Minute

// OutageSubscription is what a subscribe request decided.
type OutageSubscription struct {
	Email string
	Token string
	// SendConfirmation is false when the address is confirmed, unsubscribed,
	// suppressed, or was sent a confirmation moments ago.
	SendConfirmation bool
}

// SubscribeToOutages records an address and claims the right to send it a confirmation.
func SubscribeToOutages(db *sql.DB, email string) (*OutageSubscription, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if err := validateEmail(email); err != nil {
		return nil, err
	}
	token, err := generateToken()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTokenGenerate, err)
	}
	if _, err := db.Exec(`INSERT INTO outage_subscribers (email, token) VALUES ($1, $2) ON CONFLICT (email) DO NOTHING`, email, token); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOutageSubscriptionStore, err)
	}
	// One statement claims the send, so concurrent requests cannot each send one.
	// Unsubscribing is final: anyone can type an address into the form.
	sub := &OutageSubscription{Email: email}
	err = db.QueryRow(`
		UPDATE outage_subscribers SET confirm_sent_at = NOW()
		 WHERE email = $1 AND confirmed_at IS NULL AND unsubscribed_at IS NULL
		   AND (confirm_sent_at IS NULL OR confirm_sent_at < NOW() - make_interval(secs => $2))
		   AND NOT EXISTS (SELECT 1 FROM email_suppressions WHERE email = $1)
		RETURNING token`, email, outageConfirmResendAfter.Seconds()).Scan(&sub.Token)
	switch {
	case err == nil:
		sub.SendConfirmation = true
	case err != sql.ErrNoRows:
		return nil, fmt.Errorf("%w: %w", ErrOutageSubscriptionStore, err)
	}
	return sub, nil
}

// ReleaseOutageConfirmation gives the send claim back when the email could not go out.
func ReleaseOutageConfirmation(db *sql.DB, email string) error {
	_, err := db.Exec(`UPDATE outage_subscribers SET confirm_sent_at = NULL WHERE email = $1 AND confirmed_at IS NULL`, email)
	return err
}

// ConfirmOutageSubscription completes the opt-in of the link's address.
func ConfirmOutageSubscription(db *sql.DB, token string) error {
	return updateOutageSubscription(db, `
		UPDATE outage_subscribers SET confirmed_at = COALESCE(confirmed_at, NOW())
		 WHERE token = $1 AND unsubscribed_at IS NULL`, token)
}

// UnsubscribeFromOutages stops every email to the link's address.
func UnsubscribeFromOutages(db *sql.DB, token string) error {
	return updateOutageSubscription(db, `
		UPDATE outage_subscribers SET unsubscribed_at = COALESCE(unsubscribed_at, NOW())
		 WHERE token = $1`, token)
}

func updateOutageSubscription(db *sql.DB, query, token string) error {
	if strings.TrimSpace(token) == "" {
		return ErrOutageSubscriptionNotFound
	}
	res, err := db.Exec(query, token)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrOutageSubscriptionStore, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrOutageSubscriptionNotFound
	}
	return nil
}
