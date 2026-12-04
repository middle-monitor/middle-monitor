package workers

import (
	"database/sql"
	"log/slog"
	"time"

	"middle-monitor/backend/services"
)

// trialMailer sends one trial lifecycle email; tests swap it for a recorder.
type trialMailer func(toEmail, name, orgName string, endsAt time.Time, ended bool) error

// The reminder goes out once 3 days are left. The ended notice only covers trials
// that ended in the last 3 days, so trials that expired before this worker existed
// are never mailed.
const trialEmailWindow = "3 days"

// Claiming the row before sending means a failed send is not retried, but a slow
// one is never sent twice.
const (
	claimTrialReminders = `
		UPDATE organizations SET trial_reminder_sent_at = NOW()
		WHERE COALESCE(plan, 'free') = 'free' AND trial_reminder_sent_at IS NULL
		  AND trial_ends_at > NOW() AND trial_ends_at <= NOW() + $1::interval
		RETURNING id, name, trial_ends_at`
	claimTrialEnded = `
		UPDATE organizations SET trial_ended_sent_at = NOW()
		WHERE COALESCE(plan, 'free') = 'free' AND trial_ended_sent_at IS NULL
		  AND trial_ends_at <= NOW() AND trial_ends_at > NOW() - $1::interval
		RETURNING id, name, trial_ends_at`
)

// StartTrialEmailWorker mails org admins before and after their Pro trial ends, hourly.
func StartTrialEmailWorker(db *sql.DB) {
	// Self-hosted installs have no plans, so a trial deadline means nothing there.
	if !services.BillingEnabled() {
		return
	}
	go func() {
		for {
			runTrialEmails(db, services.SendTrialEmail)
			time.Sleep(time.Hour)
		}
	}()
	slog.Info("trial email worker started")
}

func runTrialEmails(db *sql.DB, send trialMailer) {
	sendClaimed(db, claimTrialReminders, false, send)
	sendClaimed(db, claimTrialEnded, true, send)
}

func sendClaimed(db *sql.DB, claim string, ended bool, send trialMailer) {
	rows, err := db.Query(claim, trialEmailWindow)
	if err != nil {
		slog.Error("trial email claim failed", "ended", ended, "error", err)
		return
	}
	type org struct {
		id     int64
		name   string
		endsAt time.Time
	}
	var orgs []org
	for rows.Next() {
		var o org
		if err := rows.Scan(&o.id, &o.name, &o.endsAt); err != nil {
			slog.Error("trial email scan failed", "error", err)
			continue
		}
		orgs = append(orgs, o)
	}
	rows.Close()

	for _, o := range orgs {
		admins, err := trialRecipients(db, o.id)
		if err != nil {
			slog.Error("trial email recipients failed", "org_id", o.id, "error", err)
			continue
		}
		for _, a := range admins {
			if err := send(a.email, a.name, o.name, o.endsAt, ended); err == nil {
				slog.Info("trial email sent", "org_id", o.id, "ended", ended)
			}
		}
	}
}

type trialRecipient struct{ email, name string }

// Only verified admins: an unverified address may not belong to the person who signed up.
func trialRecipients(db *sql.DB, orgID int64) ([]trialRecipient, error) {
	rows, err := db.Query(`
		SELECT u.email, COALESCE(u.name, '')
		FROM memberships m JOIN users u ON u.id = m.user_id
		WHERE m.organization_id = $1 AND m.role = 'admin' AND u.email_verified = true
		ORDER BY u.id`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []trialRecipient
	for rows.Next() {
		var r trialRecipient
		if err := rows.Scan(&r.email, &r.name); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
