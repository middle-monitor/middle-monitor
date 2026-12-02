package workers

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/lib/pq"

	"middle-monitor/backend/services"
)

// These run the tracker's SQL against a real database: opening, acknowledging
// and closing an outage is what the public page will later claim, so the rows
// must say exactly when each step happened.

func outageTestTargets() []services.OutageTarget {
	return []services.OutageTarget{
		{Slug: "control-a", Name: "A", Category: "control", URL: "https://a.example", Control: true},
		{Slug: "control-b", Name: "B", Category: "control", URL: "https://b.example", Control: true},
		{Slug: "control-c", Name: "C", Category: "control", URL: "https://c.example", Control: true},
		{Slug: "github", Name: "GitHub", Category: "code", URL: "https://api.github.com", StatusPage: "https://www.githubstatus.com", Component: "API Requests"},
	}
}

func syncOutages(t *testing.T, db *sql.DB, targets []services.OutageTarget) {
	t.Helper()
	if err := services.SyncOutageTargets(db, targets); err != nil {
		t.Fatalf("sync: %v", err)
	}
}

// addResults writes samples one minute apart ending at end, oldest first.
func addResults(t *testing.T, db *sql.DB, slug string, end time.Time, statuses ...string) {
	t.Helper()
	for i, status := range statuses {
		at := end.Add(-time.Duration(len(statuses)-1-i) * time.Minute)
		_, err := db.Exec(`
			INSERT INTO service_results (service_id, status, timestamp)
			SELECT service_id, $2, $3 FROM outage_targets WHERE slug = $1`, slug, status, at)
		if err != nil {
			t.Fatalf("add result: %v", err)
		}
	}
}

func githubEvent(t *testing.T, db *sql.DB) (started time.Time, ended, acked sql.NullTime) {
	t.Helper()
	err := db.QueryRow(`
		SELECT e.started_at, e.ended_at, e.acknowledged_at FROM outage_events e
		JOIN outage_targets t ON t.id = e.target_id WHERE t.slug = 'github'`).Scan(&started, &ended, &acked)
	if err != nil {
		t.Fatalf("github event: %v", err)
	}
	return started, ended, acked
}

func TestIntegrationOutageSyncIsIdempotentAndDropsRemovedTargets(t *testing.T) {
	db := integrationDB(t)
	syncOutages(t, db, outageTestTargets())
	syncOutages(t, db, outageTestTargets())

	var checks int
	db.QueryRow(`SELECT count(*) FROM services s JOIN organizations o ON o.id = s.organization_id WHERE o.slug = 'outages'`).Scan(&checks)
	if checks != 4 {
		t.Fatalf("a second sync must not duplicate checks: %d checks, want 4", checks)
	}

	syncOutages(t, db, outageTestTargets()[:3])
	var targets int
	db.QueryRow(`SELECT count(*) FROM outage_targets`).Scan(&targets)
	if targets != 3 {
		t.Errorf("a target dropped from the list must go: %d targets, want 3", targets)
	}
}

func TestIntegrationOutageOpensAcknowledgesAndCloses(t *testing.T) {
	db := integrationDB(t)
	syncOutages(t, db, outageTestTargets())
	t0 := time.Now().UTC().Truncate(time.Second)

	for _, c := range []string{"control-a", "control-b", "control-c"} {
		addResults(t, db, c, t0, "success", "success", "success")
	}
	addResults(t, db, "github", t0, "failure", "failure", "failure")
	evaluateOutages(db, t0)

	started, ended, acked := githubEvent(t, db)
	if !started.Equal(t0.Add(-2 * time.Minute)) {
		t.Errorf("the outage starts at its first failed sample: got %v, want %v", started, t0.Add(-2*time.Minute))
	}
	if ended.Valid || acked.Valid {
		t.Fatalf("a fresh outage is neither ended nor acknowledged: ended=%v acked=%v", ended, acked)
	}

	declared := t0.Add(time.Minute)
	if err := recordOfficialStatus(db, "github", services.OfficialIncident, declared); err != nil {
		t.Fatalf("record official: %v", err)
	}
	evaluateOutages(db, declared)
	if _, _, acked = githubEvent(t, db); !acked.Valid || !acked.Time.Equal(declared) {
		t.Errorf("acknowledged_at must be when the official page changed: got %v, want %v", acked, declared)
	}

	t1 := t0.Add(5 * time.Minute)
	for _, c := range []string{"control-a", "control-b", "control-c"} {
		addResults(t, db, c, t1, "success", "success", "success")
	}
	addResults(t, db, "github", t1, "success", "success", "success")
	evaluateOutages(db, t1)
	if _, ended, _ = githubEvent(t, db); !ended.Valid || !ended.Time.Equal(t1.Add(-2*time.Minute)) {
		t.Errorf("the outage ends at its first success: got %v, want %v", ended, t1.Add(-2*time.Minute))
	}
}

// One row per change, not per poll: the history must read as a timeline.
func TestIntegrationOfficialStatusKeepsChangesOnly(t *testing.T) {
	db := integrationDB(t)
	syncOutages(t, db, outageTestTargets())
	t0 := time.Now().UTC()

	for i, status := range []string{services.OfficialOperational, services.OfficialOperational, services.OfficialIncident, services.OfficialIncident} {
		if err := recordOfficialStatus(db, "github", status, t0.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("record: %v", err)
		}
	}
	var changes int
	db.QueryRow(`SELECT count(*) FROM outage_official_changes`).Scan(&changes)
	if changes != 2 {
		t.Errorf("unknown->operational->incident is 2 changes, got %d", changes)
	}
}

// A customer org that got the slug before it was reserved must never be
// switched to the tracker's plan or emptied of its checks.
func TestIntegrationOutageSyncNeverTakesOverACustomerOrg(t *testing.T) {
	db := integrationDB(t)
	orgID := seedOrg(t, db, services.OutagesOrgSlug)
	if _, err := db.Exec(`INSERT INTO users (organization_id, email, password_hash, name) VALUES ($1, 'owner@example.com', 'x', 'Owner')`, orgID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO services (organization_id, name, type, host, service) VALUES ($1, 'shop', 'http', 'https://shop.example', 'shop')`, orgID); err != nil {
		t.Fatalf("seed check: %v", err)
	}

	if err := services.SyncOutageTargets(db, outageTestTargets()); !errors.Is(err, services.ErrOutagesOrgSlugTaken) {
		t.Fatalf("sync on a customer org must refuse, got %v", err)
	}
	var checks int
	db.QueryRow(`SELECT count(*) FROM services WHERE organization_id = $1`, orgID).Scan(&checks)
	if checks != 1 {
		t.Errorf("the customer's check must survive, %d checks left", checks)
	}
}

// The page declared first: the outage counts as acknowledged from that
// moment, even when later polls read the page differently.
func TestIntegrationOutageDeclaredBeforeWeSawItIsAcknowledged(t *testing.T) {
	db := integrationDB(t)
	syncOutages(t, db, outageTestTargets())
	t0 := time.Now().UTC().Truncate(time.Second)
	declared := t0.Add(-10 * time.Minute)

	recordOfficialStatus(db, "github", services.OfficialIncident, declared)
	for _, c := range []string{"control-a", "control-b", "control-c"} {
		addResults(t, db, c, t0, "success", "success", "success")
	}
	addResults(t, db, "github", t0, "failure", "failure", "failure")
	recordOfficialStatus(db, "github", services.OfficialUnknown, t0)
	evaluateOutages(db, t0)

	if _, _, acked := githubEvent(t, db); !acked.Valid || !acked.Time.Equal(declared) {
		t.Errorf("an incident declared before the outage acknowledges it: got %v, want %v", acked, declared)
	}
}

// Without three samples there is no run to date an event with: none may open
// at year 1.
func TestIntegrationOutageNeedsAFullRunToOpen(t *testing.T) {
	db := integrationDB(t)
	syncOutages(t, db, outageTestTargets())
	t0 := time.Now().UTC()
	db.Exec(`UPDATE outage_targets SET measured_state = 'outage' WHERE slug = 'github'`)
	for _, c := range []string{"control-a", "control-b", "control-c"} {
		addResults(t, db, c, t0, "success", "success", "success")
	}
	addResults(t, db, "github", t0, "failure")
	evaluateOutages(db, t0)

	var events int
	db.QueryRow(`SELECT count(*) FROM outage_events`).Scan(&events)
	if events != 0 {
		t.Errorf("one sample must not open an event, got %d", events)
	}
}

// A status page we could not read for minutes says nothing current.
func TestIntegrationOutageSnapshotAgesTheOfficialStatus(t *testing.T) {
	db := integrationDB(t)
	syncOutages(t, db, outageTestTargets())
	recordOfficialStatus(db, "github", services.OfficialOperational, time.Now().UTC().Add(-10*time.Minute))

	snap, err := services.GetOutageSnapshot(db)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	for _, tg := range snap.Targets {
		if tg.Slug == "github" && tg.Official != services.OfficialUnknown {
			t.Errorf("an official status read 10 minutes ago must show unknown, got %q", tg.Official)
		}
	}
}

func burstTestTargets() []services.OutageTarget {
	targets := outageTestTargets()[:3]
	for _, slug := range []string{"svc-1", "svc-2", "svc-3", "svc-4", "svc-5", "svc-6"} {
		targets = append(targets, services.OutageTarget{Slug: slug, Name: slug, Category: "cloud", URL: "https://" + slug + ".example"})
	}
	return targets
}

func openBurst(t *testing.T, db *sql.DB) (targets []string, ended sql.NullTime) {
	t.Helper()
	err := db.QueryRow(`SELECT targets, ended_at FROM outage_bursts ORDER BY id DESC LIMIT 1`).Scan(pq.Array(&targets), &ended)
	if err != nil {
		t.Fatalf("burst: %v", err)
	}
	return targets, ended
}

// A shared provider going down is the biggest story of the month: one site
// cannot publish it, but it must not be thrown away either.
func TestIntegrationOutageBurstIsKeptNotPublished(t *testing.T) {
	db := integrationDB(t)
	syncOutages(t, db, burstTestTargets())
	t0 := time.Now().UTC().Truncate(time.Second)
	controlsAt := func(at time.Time, status string) {
		for _, c := range []string{"control-a", "control-b", "control-c"} {
			addResults(t, db, c, at, status, status, status)
		}
	}

	controlsAt(t0, "success")
	for _, s := range []string{"svc-1", "svc-2", "svc-3", "svc-4", "svc-5"} {
		addResults(t, db, s, t0, "failure", "failure", "failure")
	}
	addResults(t, db, "svc-6", t0, "success", "success", "success")
	evaluateOutages(db, t0)

	if slugs, ended := openBurst(t, db); len(slugs) != 5 || ended.Valid {
		t.Fatalf("an open burst with the 5 failing services is expected, got %v ended=%v", slugs, ended)
	}
	var events int
	db.QueryRow(`SELECT count(*) FROM outage_events`).Scan(&events)
	if events != 0 {
		t.Errorf("a burst must not publish per-service outages, got %d events", events)
	}

	t1 := t0.Add(time.Minute)
	controlsAt(t1, "success")
	addResults(t, db, "svc-6", t1, "failure")
	for _, s := range []string{"svc-1", "svc-2", "svc-3", "svc-4", "svc-5"} {
		addResults(t, db, s, t1, "failure")
	}
	evaluateOutages(db, t1)
	if slugs, _ := openBurst(t, db); len(slugs) != 6 {
		t.Errorf("a service failing later in the burst joins it: got %v", slugs)
	}

	t2 := t1.Add(time.Minute)
	controlsAt(t2, "failure")
	evaluateOutages(db, t2)
	if _, ended := openBurst(t, db); ended.Valid {
		t.Error("a minute with the controls down says nothing: the burst must stay open")
	}

	t3 := t2.Add(time.Minute)
	controlsAt(t3, "success")
	for _, s := range []string{"svc-1", "svc-2", "svc-3", "svc-4", "svc-5", "svc-6"} {
		addResults(t, db, s, t3, "success")
	}
	evaluateOutages(db, t3)
	if _, ended := openBurst(t, db); !ended.Valid || !ended.Time.Equal(t3) {
		t.Errorf("the burst ends when failures stop coming together: ended=%v, want %v", ended, t3)
	}
}

// A customer owning the slug is permanent: retrying every minute would only
// fill the logs, so the tracker stops instead of looping.
func TestIntegrationOutageTrackerStopsOnACustomerOrg(t *testing.T) {
	db := integrationDB(t)
	orgID := seedOrg(t, db, services.OutagesOrgSlug)
	if _, err := db.Exec(`INSERT INTO users (organization_id, email, password_hash, name) VALUES ($1, 'owner@example.com', 'x', 'Owner')`, orgID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	done := make(chan bool, 1)
	go func() { done <- syncOutagesUntilReady(db, outageTestTargets()) }()
	select {
	case ready := <-done:
		if ready {
			t.Error("the tracker must not start on a customer org")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a customer org is a permanent error: the sync must stop, not retry")
	}
}
