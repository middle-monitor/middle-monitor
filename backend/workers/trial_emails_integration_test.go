package workers

import (
	"database/sql"
	"sort"
	"strings"
	"testing"
	"time"
)

type sentTrialMail struct {
	to    string
	org   string
	ended bool
}

func recordTrialMails(sent *[]sentTrialMail) trialMailer {
	return func(toEmail, _, orgName string, _ time.Time, ended bool) error {
		*sent = append(*sent, sentTrialMail{toEmail, orgName, ended})
		return nil
	}
}

// seedTrialOrg inserts an org whose trial ends `in` from now (negative: already ended).
func seedTrialOrg(t *testing.T, db *sql.DB, slug, plan string, in time.Duration) int64 {
	t.Helper()
	var id int64
	err := db.QueryRow(`
		INSERT INTO organizations (name, slug, plan, trial_ends_at)
		VALUES ($1, $1, $2, NOW() + ($3 || ' seconds')::interval) RETURNING id`,
		slug, plan, int(in.Seconds()),
	).Scan(&id)
	if err != nil {
		t.Fatalf("seed trial org: %v", err)
	}
	return id
}

func seedMember(t *testing.T, db *sql.DB, orgID int64, email, role string, verified bool) {
	t.Helper()
	var userID int64
	err := db.QueryRow(`
		INSERT INTO users (organization_id, email, password_hash, name, email_verified)
		VALUES ($1, $2, 'x', $2, $3) RETURNING id`, orgID, email, verified,
	).Scan(&userID)
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, $3)`, userID, orgID, role); err != nil {
		t.Fatalf("seed membership: %v", err)
	}
}

func mailKeys(sent []sentTrialMail) []string {
	var keys []string
	for _, m := range sent {
		kind := "reminder"
		if m.ended {
			kind = "ended"
		}
		keys = append(keys, m.org+"/"+kind+"/"+m.to)
	}
	sort.Strings(keys)
	return keys
}

// The trial emails are the only nudge from trial to paid: each one must reach the
// admin who signed up exactly once, and never a paying customer or a long-lapsed org.
func TestTrialEmailsReachTrialAdminsOnce(t *testing.T) {
	db := integrationDB(t)

	ending := seedTrialOrg(t, db, "ending", "free", 2*24*time.Hour)
	seedMember(t, db, ending, "admin@ending.test", "admin", true)
	seedMember(t, db, ending, "unverified@ending.test", "admin", false)
	seedMember(t, db, ending, "dev@ending.test", "read_write", true)

	justEnded := seedTrialOrg(t, db, "just-ended", "free", -time.Hour)
	seedMember(t, db, justEnded, "admin@just-ended.test", "admin", true)

	paying := seedTrialOrg(t, db, "paying", "pro", 2*24*time.Hour)
	seedMember(t, db, paying, "admin@paying.test", "admin", true)

	lapsed := seedTrialOrg(t, db, "lapsed", "free", -10*24*time.Hour)
	seedMember(t, db, lapsed, "admin@lapsed.test", "admin", true)

	early := seedTrialOrg(t, db, "early", "free", 10*24*time.Hour)
	seedMember(t, db, early, "admin@early.test", "admin", true)

	var sent []sentTrialMail
	runTrialEmails(db, recordTrialMails(&sent))

	want := []string{"ending/reminder/admin@ending.test", "just-ended/ended/admin@just-ended.test"}
	if got := mailKeys(sent); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("first run sent %v, want %v", got, want)
	}

	// The worker runs hourly: a second pass must not mail anyone again.
	sent = nil
	runTrialEmails(db, recordTrialMails(&sent))
	if len(sent) != 0 {
		t.Fatalf("second run sent %v, want nothing", mailKeys(sent))
	}
}

// A trial reminded at day 11 still needs its ended notice at day 14.
func TestTrialEndedFollowsReminder(t *testing.T) {
	db := integrationDB(t)
	org := seedTrialOrg(t, db, "ending", "free", 2*24*time.Hour)
	seedMember(t, db, org, "admin@ending.test", "admin", true)

	var sent []sentTrialMail
	runTrialEmails(db, recordTrialMails(&sent))

	if _, err := db.Exec(`UPDATE organizations SET trial_ends_at = NOW() - interval '1 hour' WHERE id = $1`, org); err != nil {
		t.Fatalf("expire trial: %v", err)
	}
	runTrialEmails(db, recordTrialMails(&sent))

	want := []string{"ending/ended/admin@ending.test", "ending/reminder/admin@ending.test"}
	if got := mailKeys(sent); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("sent %v, want %v", got, want)
	}
}
