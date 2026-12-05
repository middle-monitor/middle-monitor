package workers

import (
	"database/sql"
	"testing"
	"time"

	"middle-monitor/backend/services"
)

type sentRoastReport struct {
	email, token string
	report       *services.Roast
}

func seedInstantRoast(t *testing.T, db *sql.DB, url string, status int) string {
	t.Helper()
	facts := &services.RoastFacts{URL: url, Up: true, StatusCode: status}
	score, parts := services.ScoreRoast(*facts)
	r := &services.Roast{Kind: services.RoastKindInstant, URL: url, Score: score, Parts: parts, Facts: facts, Text: "roasted"}
	if err := services.SaveRoast(db, r); err != nil {
		t.Fatalf("save roast: %v", err)
	}
	return r.PublicID
}

func watchedServiceID(t *testing.T, db *sql.DB, token string) int64 {
	t.Helper()
	var id sql.NullInt64
	if err := db.QueryRow(`SELECT service_id FROM roast_watches WHERE token = $1`, token).Scan(&id); err != nil {
		t.Fatalf("read watch: %v", err)
	}
	return id.Int64
}

// The whole promise of the page: confirm, get checked for a week by the real
// worker pipeline, receive one weekly roast built from those results, and leave
// nothing running behind.
func TestRoastWatchRunsAWeekAndReportsOnce(t *testing.T) {
	db := integrationDB(t)
	publicID := seedInstantRoast(t, db, "https://example.com/", 200)

	req, err := services.RequestRoastWatch(db, publicID, "Dev@Example.com")
	if err != nil || !req.SendConfirmation {
		t.Fatalf("request watch: %+v %v", req, err)
	}
	// Nothing is checked before the address is confirmed.
	if id := watchedServiceID(t, db, req.Token); id != 0 {
		t.Fatalf("check created before confirmation: %d", id)
	}
	if err := services.ConfirmRoastWatch(db, req.Token); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	serviceID := watchedServiceID(t, db, req.Token)
	var interval int
	if err := db.QueryRow(`SELECT service_interval FROM services WHERE id = $1`, serviceID).Scan(&interval); err != nil {
		t.Fatalf("watch check missing: %v", err)
	}
	if interval != 300 {
		t.Fatalf("watch checks every %ds, the page promises 5 minutes", interval)
	}
	// Confirming twice (a double click on the email link) starts one check only.
	if err := services.ConfirmRoastWatch(db, req.Token); err != nil || watchedServiceID(t, db, req.Token) != serviceID {
		t.Fatalf("second confirmation changed the watch: %v", err)
	}

	start := time.Now().UTC().Add(-time.Hour)
	for i := 0; i < 10; i++ {
		status := "success"
		if i == 4 || i == 5 {
			status = "failure"
		}
		if _, err := db.Exec(`INSERT INTO service_results (service_id, status, latency, timestamp) VALUES ($1, $2, 200, $3)`,
			serviceID, status, start.Add(time.Duration(i)*5*time.Minute)); err != nil {
			t.Fatalf("seed result: %v", err)
		}
	}

	var sent []sentRoastReport
	record := func(email, token string, report *services.Roast) error {
		sent = append(sent, sentRoastReport{email, token, report})
		return nil
	}
	runRoastReports(db, time.Now().UTC(), record)
	if len(sent) != 0 {
		t.Fatal("report sent before the week was over")
	}
	weekLater := time.Now().UTC().Add(services.RoastWatchDuration + time.Minute)
	runRoastReports(db, weekLater, record)
	runRoastReports(db, weekLater.Add(time.Hour), record)
	if len(sent) != 1 {
		t.Fatalf("%d reports sent, want exactly one", len(sent))
	}
	got := sent[0]
	if got.email != "dev@example.com" || got.report.Week == nil || got.report.Week.Incidents != 1 || got.report.Week.UptimePct != 80 {
		t.Fatalf("report does not reflect the week: %+v %+v", got, got.report.Week)
	}
	var left int
	if err := db.QueryRow(`SELECT count(*) FROM services WHERE id = $1`, serviceID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("watch check still running after the report: %d %v", left, err)
	}
	// The emailed link opens the weekly roast.
	if _, err := services.GetRoast(db, got.report.PublicID); err != nil {
		t.Fatalf("weekly roast not readable: %v", err)
	}
}

// Unsubscribing stops the checks at once and silences the weekly email, and a
// stranger cannot start a new watch for that address afterwards.
func TestRoastWatchUnsubscribeIsFinal(t *testing.T) {
	db := integrationDB(t)
	publicID := seedInstantRoast(t, db, "https://example.com/", 200)
	req, err := services.RequestRoastWatch(db, publicID, "dev@example.com")
	if err != nil {
		t.Fatalf("request watch: %v", err)
	}
	if err := services.ConfirmRoastWatch(db, req.Token); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	serviceID := watchedServiceID(t, db, req.Token)
	if err := services.UnsubscribeRoastWatch(db, req.Token); err != nil {
		t.Fatalf("unsubscribe: %v", err)
	}
	var left int
	if err := db.QueryRow(`SELECT count(*) FROM services WHERE id = $1`, serviceID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("check survived the unsubscribe: %d %v", left, err)
	}
	var sent int
	runRoastReports(db, time.Now().UTC().Add(services.RoastWatchDuration+time.Hour), func(string, string, *services.Roast) error {
		sent++
		return nil
	})
	if sent != 0 {
		t.Fatal("weekly roast mailed to an unsubscribed address")
	}
	again, err := services.RequestRoastWatch(db, seedInstantRoast(t, db, "https://other.example/", 200), "dev@example.com")
	if err != nil || again.SendConfirmation {
		t.Fatalf("new confirmation sent to an unsubscribed address: %+v %v", again, err)
	}
}

// A site that answers our roast with 403 (a bot wall) is healthy as far as the
// week goes: that answer becomes the expected status of the watch check.
func TestRoastWatchKeepsA4xxAsTheHealthyAnswer(t *testing.T) {
	db := integrationDB(t)
	req, err := services.RequestRoastWatch(db, seedInstantRoast(t, db, "https://walled.example/", 403), "dev@example.com")
	if err != nil {
		t.Fatalf("request watch: %v", err)
	}
	if err := services.ConfirmRoastWatch(db, req.Token); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	var expected sql.NullInt64
	if err := db.QueryRow(`SELECT expected_status_code FROM services WHERE id = $1`, watchedServiceID(t, db, req.Token)).Scan(&expected); err != nil {
		t.Fatalf("read check: %v", err)
	}
	if expected.Int64 != 403 {
		t.Fatalf("expected status = %v, a week of 403 would read as one long outage", expected)
	}
}
