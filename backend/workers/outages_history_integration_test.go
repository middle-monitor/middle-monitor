package workers

import (
	"database/sql"
	"testing"
	"time"

	"middle-monitor/backend/services"
)

// The public page draws its timelines from these rows with no verdict on top:
// a green stretch must mean we measured the service up, never that we were
// not looking.

func controlsUp(t *testing.T, db *sql.DB, at time.Time) {
	t.Helper()
	for _, c := range []string{"control-a", "control-b", "control-c"} {
		addResults(t, db, c, at, "success", "success", "success")
	}
}

func measuredChanges(t *testing.T, db *sql.DB, slug string) []services.PublicOutageChange {
	t.Helper()
	rows, err := db.Query(`
		SELECT c.state, c.changed_at FROM outage_measured_changes c
		JOIN outage_targets t ON t.id = c.target_id WHERE t.slug = $1 ORDER BY c.changed_at, c.id`, slug)
	if err != nil {
		t.Fatalf("changes: %v", err)
	}
	defer rows.Close()
	var out []services.PublicOutageChange
	for rows.Next() {
		var c services.PublicOutageChange
		if err := rows.Scan(&c.State, &c.At); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out = append(out, c)
	}
	return out
}

func TestIntegrationOutageTimelineKeepsDatedChangesOnly(t *testing.T) {
	db := integrationDB(t)
	syncOutages(t, db, outageTestTargets())
	t0 := time.Now().UTC().Truncate(time.Second)

	controlsUp(t, db, t0)
	addResults(t, db, "github", t0, "success", "success", "success")
	evaluateOutages(db, t0)
	evaluateOutages(db, t0.Add(30*time.Second))

	t1 := t0.Add(5 * time.Minute)
	controlsUp(t, db, t1)
	addResults(t, db, "github", t1, "failure", "failure", "failure")
	evaluateOutages(db, t1)

	t2 := t1.Add(5 * time.Minute)
	addResults(t, db, "github", t2, "failure")
	evaluateOutages(db, t2) // controls are stale by now: we saw nothing

	got := measuredChanges(t, db, "github")
	want := []services.PublicOutageChange{
		{State: services.MeasuredUp, At: t0.Add(-2 * time.Minute)},
		{State: services.MeasuredOutage, At: t1.Add(-2 * time.Minute)},
		{State: services.MeasuredUnknown, At: t2},
	}
	if len(got) != len(want) {
		t.Fatalf("one row per change, dated like the events: got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].State != want[i].State || !got[i].At.Equal(want[i].At) {
			t.Errorf("change %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

// A worker or box restart leaves no rows at all: only the heartbeat tells.
func TestIntegrationOutageTrackerGapIsRecorded(t *testing.T) {
	db := integrationDB(t)
	syncOutages(t, db, outageTestTargets())
	t0 := time.Now().UTC().Truncate(time.Second)

	evaluateOutages(db, t0)
	evaluateOutages(db, t0.Add(time.Minute))
	var gaps int
	if err := db.QueryRow(`SELECT count(*) FROM outage_tracker_gaps`).Scan(&gaps); err != nil {
		t.Fatalf("count gaps: %v", err)
	}
	if gaps != 0 {
		t.Fatalf("a beat every minute is no gap, got %d", gaps)
	}

	resumed := t0.Add(20 * time.Minute)
	evaluateOutages(db, resumed)
	var from, to time.Time
	if err := db.QueryRow(`SELECT started_at, ended_at FROM outage_tracker_gaps`).Scan(&from, &to); err != nil {
		t.Fatalf("a 19-minute silence must be recorded: %v", err)
	}
	if !from.Equal(t0.Add(time.Minute)) || !to.Equal(resumed) {
		t.Errorf("gap from the last beat to the next: got %v-%v, want %v-%v", from, to, t0.Add(time.Minute), resumed)
	}
}

// An unreadable page must stop showing the last status it gave: drawing it as
// still operational would put words in its mouth.
func TestIntegrationOfficialStatusGoesUnknownWhenUnread(t *testing.T) {
	db := integrationDB(t)
	syncOutages(t, db, outageTestTargets())
	t0 := time.Now().UTC().Truncate(time.Second)
	if err := recordOfficialStatus(db, "github", services.OfficialOperational, t0); err != nil {
		t.Fatalf("record: %v", err)
	}

	statusAfter := func(at time.Time) string {
		if err := markOfficialStale(db, "github", at); err != nil {
			t.Fatalf("mark stale: %v", err)
		}
		var status string
		if err := db.QueryRow(`SELECT official_status FROM outage_targets WHERE slug = 'github'`).Scan(&status); err != nil {
			t.Fatalf("status: %v", err)
		}
		return status
	}
	if got := statusAfter(t0.Add(2 * time.Minute)); got != services.OfficialOperational {
		t.Errorf("one or two failed reads keep the status, got %q", got)
	}
	if got := statusAfter(t0.Add(4 * time.Minute)); got != services.OfficialUnknown {
		t.Errorf("past three minutes unread the status is unknown, got %q", got)
	}
	statusAfter(t0.Add(5 * time.Minute))
	var changes int
	var since time.Time
	if err := db.QueryRow(`SELECT count(*), max(changed_at) FROM outage_official_changes WHERE status = 'unknown'`).Scan(&changes, &since); err != nil {
		t.Fatalf("unknown changes: %v", err)
	}
	if changes != 1 {
		t.Errorf("going unknown is one change, not one per failed read: %d", changes)
	}
	if !since.Equal(t0) {
		t.Errorf("nothing was read after the last good read: unknown from %v, want %v", since, t0)
	}
}

func TestIntegrationPublicOutagesShowsTheWeekNotTheControls(t *testing.T) {
	db := integrationDB(t)
	syncOutages(t, db, outageTestTargets())
	now := time.Now().UTC().Truncate(time.Second)
	old := now.Add(-10 * 24 * time.Hour)
	if _, err := db.Exec(`INSERT INTO outage_measured_changes (target_id, state, changed_at)
	         SELECT id, s.state, s.at FROM outage_targets, (VALUES ('outage', $1::timestamptz), ('up', $2::timestamptz), ('outage', $3::timestamptz)) s(state, at)
	         WHERE slug = 'github'`, old, old.Add(time.Hour), now.Add(-time.Hour)); err != nil {
		t.Fatalf("seed changes: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO outage_tracker_heartbeat (beat_at) VALUES ($1)`, now.Add(-10*time.Minute)); err != nil {
		t.Fatalf("seed heartbeat: %v", err)
	}

	pub, err := services.GetPublicOutages(db, now)
	if err != nil {
		t.Fatalf("public: %v", err)
	}
	if len(pub.Services) != 1 || pub.Services[0].Slug != "github" {
		t.Fatalf("controls are our instruments, not services to show: %+v", pub.Services)
	}
	gh := pub.Services[0]
	if !gh.HasOfficialPage {
		t.Error("github declares a status page")
	}
	if len(gh.Measured) != 2 || gh.Measured[0].State != "up" || gh.Measured[1].State != "outage" {
		t.Errorf("the week opens with the last state before it, older changes stay out: %+v", gh.Measured)
	}
	if len(pub.Gaps) != 1 || !pub.Gaps[0].To.Equal(now) {
		t.Errorf("a tracker silent for 10 minutes is an open gap up to now: %+v", pub.Gaps)
	}
}

// An unreadable spell after a declared incident must not erase the declaration.
func TestIntegrationOutageAcknowledgementIgnoresUnreadSpells(t *testing.T) {
	db := integrationDB(t)
	syncOutages(t, db, outageTestTargets())
	t0 := time.Now().UTC().Truncate(time.Second)
	if err := recordOfficialStatus(db, "github", services.OfficialIncident, t0.Add(-20*time.Minute)); err != nil {
		t.Fatalf("record: %v", err)
	}
	if err := markOfficialStale(db, "github", t0.Add(-10*time.Minute)); err != nil {
		t.Fatalf("mark stale: %v", err)
	}
	controlsUp(t, db, t0)
	addResults(t, db, "github", t0, "failure", "failure", "failure")
	evaluateOutages(db, t0)
	if _, _, acked := githubEvent(t, db); !acked.Valid || !acked.Time.Equal(t0.Add(-20*time.Minute)) {
		t.Errorf("declared before it started, then unread: still acknowledged at the declaration, got %v", acked)
	}
}

// A failing evaluation measured nothing: it must not keep the heartbeat alive.
func TestIntegrationOutageHeartbeatFollowsEvaluation(t *testing.T) {
	db := integrationDB(t)
	syncOutages(t, db, outageTestTargets())
	t0 := time.Now().UTC().Truncate(time.Second)
	evaluateOutages(db, t0)
	broken, err := sql.Open("postgres", "postgres://nobody@127.0.0.1:1/none?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer broken.Close()
	evaluateOutages(broken, t0.Add(time.Minute))
	var beat time.Time
	if err := db.QueryRow(`SELECT beat_at FROM outage_tracker_heartbeat`).Scan(&beat); err != nil {
		t.Fatalf("beat: %v", err)
	}
	if !beat.Equal(t0) {
		t.Errorf("the beat must stay at the last evaluation that worked: %v, want %v", beat, t0)
	}
}
