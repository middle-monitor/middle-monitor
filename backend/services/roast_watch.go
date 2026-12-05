package services

import (
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// After a roast, a visitor can have the site watched for a week: a plain HTTP
// check in a dedicated organization, run by the worker like any other.
const (
	RoastWatchDuration      = 7 * 24 * time.Hour
	RoastWatchInterval      = 5 * time.Minute
	roastOrgSlug            = "roast-watch"
	roastOrgName            = "Uptime Roast watches"
	roastRetentionDays      = 14
	roastCheckMaxAttempts   = 2
	roastConfirmResendAfter = 10 * time.Minute
	// The form mails any address it is given, through the account that also
	// sends password resets: past this, spraying addresses costs us nothing.
	roastConfirmHourlyCap = 200
	// Each watch probes a third-party site every few minutes for a week.
	roastMaxOpenWatches = 500
)

// RoastWatchRequest is what a watch request decided.
type RoastWatchRequest struct {
	Email string
	Token string
	URL   string
	// SendConfirmation is false when the address already has a watch running,
	// unsubscribed once, is suppressed, or was sent a confirmation moments ago.
	SendConfirmation bool
}

// RequestRoastWatch records a pending watch for an instant roast and claims the confirmation email.
func RequestRoastWatch(db *sql.DB, publicID, email string) (*RoastWatchRequest, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if err := validateEmail(email); err != nil {
		return nil, err
	}
	roast, err := GetRoast(db, publicID)
	if err != nil {
		return nil, err
	}
	if roast.Kind != RoastKindInstant {
		return nil, ErrRoastNotFound
	}
	var open, sentLastHour int
	if err := db.QueryRow(`
		SELECT (SELECT count(*) FROM roast_watches WHERE started_at IS NOT NULL AND report_sent_at IS NULL AND unsubscribed_at IS NULL),
		       (SELECT count(*) FROM roast_watches WHERE confirm_sent_at > NOW() - INTERVAL '1 hour')`).Scan(&open, &sentLastHour); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	if open >= roastMaxOpenWatches {
		return nil, ErrRoastWatchFull
	}
	token, err := generateToken()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTokenGenerate, err)
	}
	// A pending, unconfirmed watch follows the latest roast; a running one is left alone.
	if _, err := db.Exec(`
		INSERT INTO roast_watches (email, token, roast_id, url, expected_status)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (email) WHERE report_sent_at IS NULL AND unsubscribed_at IS NULL
		DO UPDATE SET roast_id = EXCLUDED.roast_id, url = EXCLUDED.url, expected_status = EXCLUDED.expected_status
		 WHERE roast_watches.started_at IS NULL`,
		email, token, roast.id, roast.URL, watchExpectedStatus(roast.Facts)); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	req := &RoastWatchRequest{Email: email, URL: roast.URL}
	if sentLastHour >= roastConfirmHourlyCap {
		slog.Warn("roast confirmation cap reached", "sent_last_hour", sentLastHour)
		return req, nil
	}
	// One statement claims the send. Unsubscribing is final: anyone can type an address.
	err = db.QueryRow(`
		UPDATE roast_watches SET confirm_sent_at = NOW()
		 WHERE email = $1 AND started_at IS NULL AND report_sent_at IS NULL AND unsubscribed_at IS NULL
		   AND (confirm_sent_at IS NULL OR confirm_sent_at < NOW() - make_interval(secs => $2))
		   AND NOT EXISTS (SELECT 1 FROM roast_watches WHERE email = $1 AND unsubscribed_at IS NOT NULL)
		   AND NOT EXISTS (SELECT 1 FROM email_suppressions WHERE email = $1)
		RETURNING token`, email, roastConfirmResendAfter.Seconds()).Scan(&req.Token)
	switch {
	case err == nil:
		req.SendConfirmation = true
	case err != sql.ErrNoRows:
		return nil, fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	return req, nil
}

// watchExpectedStatus keeps a 4xx the site gave our roast (a bot wall, a login
// page) as the healthy answer, so a week of 403 is not reported as an outage.
func watchExpectedStatus(f *RoastFacts) *int {
	if f == nil || f.StatusCode < 400 || f.StatusCode >= 500 {
		return nil
	}
	code := f.StatusCode
	return &code
}

// ReleaseRoastWatchConfirmation gives the send claim back when the email could not go out.
func ReleaseRoastWatchConfirmation(db *sql.DB, token string) error {
	_, err := db.Exec(`UPDATE roast_watches SET confirm_sent_at = NULL WHERE token = $1 AND started_at IS NULL`, token)
	return err
}

// ConfirmRoastWatch completes the opt-in and starts the week-long check.
func ConfirmRoastWatch(db *sql.DB, token string) error {
	if strings.TrimSpace(token) == "" {
		return ErrRoastWatchNotFound
	}
	orgID, err := ensureRoastOrg(db)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	defer tx.Rollback()

	var id int64
	var url string
	var expected sql.NullInt64
	var started sql.NullTime
	err = tx.QueryRow(`
		SELECT id, url, expected_status, started_at FROM roast_watches
		 WHERE token = $1 AND unsubscribed_at IS NULL AND report_sent_at IS NULL FOR UPDATE`, token).
		Scan(&id, &url, &expected, &started)
	if err == sql.ErrNoRows {
		return ErrRoastWatchNotFound
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	if started.Valid {
		return nil
	}
	var serviceID int64
	if err := tx.QueryRow(`
		INSERT INTO services (organization_id, name, display_name, type, host, service, service_interval, max_attempts, expected_status_code)
		VALUES ($1, $2, $3, 'http', $3, $2, $4, $5, $6) RETURNING id`,
		orgID, fmt.Sprintf("roast-watch-%d", id), url, int(RoastWatchInterval.Seconds()), roastCheckMaxAttempts, expected).Scan(&serviceID); err != nil {
		return fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	if _, err := tx.Exec(`UPDATE roast_watches SET started_at = NOW(), service_id = $2 WHERE id = $1`, id, serviceID); err != nil {
		return fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	return nil
}

// UnsubscribeRoastWatch stops the watch of the link's address and every later email.
func UnsubscribeRoastWatch(db *sql.DB, token string) error {
	if strings.TrimSpace(token) == "" {
		return ErrRoastWatchNotFound
	}
	var serviceID sql.NullInt64
	err := db.QueryRow(`
		UPDATE roast_watches SET unsubscribed_at = COALESCE(unsubscribed_at, NOW())
		 WHERE token = $1 RETURNING service_id`, token).Scan(&serviceID)
	if err == sql.ErrNoRows {
		return ErrRoastWatchNotFound
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	if serviceID.Valid {
		if _, err := db.Exec(`DELETE FROM services WHERE id = $1`, serviceID.Int64); err != nil {
			return fmt.Errorf("%w: %w", ErrRoastStore, err)
		}
	}
	return nil
}

// ensureRoastOrg creates the watches' organization on the custom plan (no check cap).
func ensureRoastOrg(db *sql.DB) (int64, error) {
	var id int64
	var hasMembers bool
	_, err := db.Exec(`
		INSERT INTO organizations (name, slug, plan, custom_retention_days)
		VALUES ($1, $2, 'custom', $3)
		ON CONFLICT (slug) DO NOTHING`, roastOrgName, roastOrgSlug, roastRetentionDays)
	if err == nil {
		err = db.QueryRow(`
			SELECT o.id, EXISTS (SELECT 1 FROM users WHERE organization_id = o.id)
			    OR EXISTS (SELECT 1 FROM memberships WHERE organization_id = o.id)
			  FROM organizations o WHERE o.slug = $1`, roastOrgSlug).Scan(&id, &hasMembers)
	}
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	// Someone's organization took the slug first: never put checks in it.
	if hasMembers {
		return 0, ErrRoastOrgSlugTaken
	}
	return id, nil
}

// DueRoastWatch is a finished watch whose weekly roast is to be sent.
type DueRoastWatch struct {
	ID        int64
	Email     string
	Token     string
	URL       string
	ServiceID sql.NullInt64
}

// ClaimDueRoastWatches marks the watches that ran a full week as reported and returns them.
// Claiming first means a failed send is not retried, but a slow one is never sent twice.
func ClaimDueRoastWatches(db *sql.DB, now time.Time) ([]DueRoastWatch, error) {
	rows, err := db.Query(`
		UPDATE roast_watches SET report_sent_at = $1
		 WHERE started_at <= $2 AND report_sent_at IS NULL AND unsubscribed_at IS NULL
		RETURNING id, email, token, url, service_id`, now, now.Add(-RoastWatchDuration))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	defer rows.Close()
	var due []DueRoastWatch
	for rows.Next() {
		var d DueRoastWatch
		if err := rows.Scan(&d.ID, &d.Email, &d.Token, &d.URL, &d.ServiceID); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrRoastStore, err)
		}
		due = append(due, d)
	}
	return due, rows.Err()
}

// RoastWatchSamples reads every result of the watch's check: it was created for
// this watch only, so no time filter (service_results has no time zone) is needed.
func RoastWatchSamples(db *sql.DB, serviceID int64) ([]RoastSample, error) {
	rows, err := db.Query(`
		SELECT timestamp, status = 'failure', COALESCE(latency, 0) FROM service_results
		 WHERE service_id = $1`, serviceID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	defer rows.Close()
	var samples []RoastSample
	for rows.Next() {
		var s RoastSample
		if err := rows.Scan(&s.At, &s.Failed, &s.LatencyMs); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrRoastStore, err)
		}
		samples = append(samples, s)
	}
	return samples, rows.Err()
}

// FinishRoastWatch links the weekly roast to its watch and removes the check.
func FinishRoastWatch(db *sql.DB, w DueRoastWatch, report *Roast) error {
	if _, err := db.Exec(`UPDATE roast_watches SET report_roast_id = $2 WHERE id = $1`, w.ID, report.id); err != nil {
		return fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	if w.ServiceID.Valid {
		if _, err := db.Exec(`DELETE FROM services WHERE id = $1`, w.ServiceID.Int64); err != nil {
			return fmt.Errorf("%w: %w", ErrRoastStore, err)
		}
	}
	return nil
}

// IsEmailSuppressed reports whether an address asked never to be mailed again.
func IsEmailSuppressed(db *sql.DB, email string) (bool, error) {
	var suppressed bool
	err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM email_suppressions WHERE email = $1)`, email).Scan(&suppressed)
	return suppressed, err
}
