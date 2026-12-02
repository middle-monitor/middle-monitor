package services

import (
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// A second confirmation email for one address waits this long: the public form
// must not become a way to flood someone's inbox.
const outageConfirmResendAfter = 10 * time.Minute

// The form sends to any address it is given, through the SMTP account that also
// carries password resets and alerts: past this many confirmations an hour,
// spraying addresses stops costing us our sender reputation.
const outageConfirmHourlyCap = 300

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
	sub := &OutageSubscription{Email: email}
	var sentLastHour int
	if err := db.QueryRow(`SELECT count(*) FROM outage_subscribers WHERE confirm_sent_at > NOW() - INTERVAL '1 hour'`).Scan(&sentLastHour); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOutageSubscriptionStore, err)
	}
	if sentLastHour >= outageConfirmHourlyCap {
		slog.Warn("outage confirmation cap reached", "sent_last_hour", sentLastHour)
		return sub, nil
	}
	// One statement claims the send, so concurrent requests cannot each send one.
	// Unsubscribing is final: anyone can type an address into the form.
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
