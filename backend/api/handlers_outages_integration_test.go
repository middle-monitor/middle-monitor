package api

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"middle-monitor/backend/services"
)

// The /outages form is public and sends email to whatever address it is
// given. These tests hold the lines that keep it from being abused: double
// opt-in, no inbox flooding, the global suppression list, and no way to learn
// who subscribed.

func outageSubscribersDB(t *testing.T) *sql.DB {
	t.Helper()
	db := platformAdminIntegrationDB(t)
	if _, err := db.Exec(`TRUNCATE outage_subscribers, email_suppressions`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return db
}

func subscribe(t *testing.T, db *sql.DB, email string) *services.OutageSubscription {
	t.Helper()
	sub, err := services.SubscribeToOutages(db, email)
	if err != nil {
		t.Fatalf("subscribe %s: %v", email, err)
	}
	return sub
}

func postOutage(t *testing.T, h http.HandlerFunc, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest("POST", "/", strings.NewReader(body)))
	return rec
}

func TestIntegrationOutageSubscriptionNeedsConfirmation(t *testing.T) {
	db := outageSubscribersDB(t)
	sub := subscribe(t, db, "Dev@Example.com")
	if !sub.SendConfirmation || sub.Email != "dev@example.com" {
		t.Fatalf("a new address gets one confirmation, normalized: %+v", sub)
	}
	var confirmed sql.NullTime
	db.QueryRow(`SELECT confirmed_at FROM outage_subscribers WHERE email = 'dev@example.com'`).Scan(&confirmed)
	if confirmed.Valid {
		t.Fatal("nothing but the confirmation may be sent before the link is clicked")
	}

	if err := services.ConfirmOutageSubscription(db, sub.Token); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if again := subscribe(t, db, "dev@example.com"); again.SendConfirmation {
		t.Errorf("a confirmed address is not asked again: %+v", again)
	}
	var token string
	db.QueryRow(`SELECT token FROM outage_subscribers WHERE email = 'dev@example.com'`).Scan(&token)
	if token != sub.Token {
		t.Error("subscribing again must keep the link already sent")
	}
}

// The form must not become a way to flood someone else's inbox.
func TestIntegrationOutageConfirmationIsNotResentRightAway(t *testing.T) {
	db := outageSubscribersDB(t)
	subscribe(t, db, "victim@example.com")
	if again := subscribe(t, db, "victim@example.com"); again.SendConfirmation {
		t.Error("a second confirmation within 10 minutes must not be sent")
	}
}

// An address that opted out of everything we send stays out.
func TestIntegrationOutageSubscriptionRespectsSuppressions(t *testing.T) {
	db := outageSubscribersDB(t)
	db.Exec(`INSERT INTO email_suppressions (email) VALUES ('gone@example.com')`)
	if sub := subscribe(t, db, "gone@example.com"); sub.SendConfirmation {
		t.Error("a suppressed address must not receive a confirmation")
	}
}

// Anyone can type an address into the form: once its owner unsubscribed, no
// one may make the tracker write to it again.
func TestIntegrationOutageUnsubscribeIsFinal(t *testing.T) {
	db := outageSubscribersDB(t)
	first := subscribe(t, db, "gone-for-good@example.com")
	if err := services.UnsubscribeFromOutages(db, first.Token); err != nil {
		t.Fatalf("unsubscribe: %v", err)
	}
	db.Exec(`UPDATE outage_subscribers SET confirm_sent_at = NOW() - INTERVAL '1 day'`)

	if again := subscribe(t, db, "gone-for-good@example.com"); again.SendConfirmation {
		t.Error("an unsubscribed address must never get another confirmation")
	}
	if err := services.ConfirmOutageSubscription(db, first.Token); err != services.ErrOutageSubscriptionNotFound {
		t.Errorf("confirming after unsubscribing must fail, got %v", err)
	}
}

// The throttle must hold under parallel requests, not only one after another.
func TestIntegrationOutageConcurrentSubscribesSendOnce(t *testing.T) {
	db := outageSubscribersDB(t)
	const requests = 10
	sent := make(chan bool, requests)
	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sub, err := services.SubscribeToOutages(db, "flooded@example.com")
			sent <- err == nil && sub.SendConfirmation
		}()
	}
	wg.Wait()
	close(sent)
	count := 0
	for s := range sent {
		if s {
			count++
		}
	}
	if count != 1 {
		t.Errorf("%d parallel requests must send exactly one confirmation, sent %d", requests, count)
	}
}

// A confirmation that never left must not block the retry for ten minutes.
func TestIntegrationOutageFailedSendCanBeRetried(t *testing.T) {
	db := outageSubscribersDB(t)
	subscribe(t, db, "retry@example.com")
	if err := services.ReleaseOutageConfirmation(db, "retry@example.com"); err != nil {
		t.Fatalf("release: %v", err)
	}
	if again := subscribe(t, db, "retry@example.com"); !again.SendConfirmation {
		t.Error("after a failed send the next request must send the confirmation")
	}
}

// New, known and suppressed addresses get the same answer: the form must not
// tell who is on the list.
func TestIntegrationOutageSubscribeAnswersTheSameForEveryone(t *testing.T) {
	db := outageSubscribersDB(t)
	subscribe(t, db, "known@example.com")
	db.Exec(`INSERT INTO email_suppressions (email) VALUES ('gone@example.com')`)

	var bodies []string
	for _, email := range []string{"new@example.com", "known@example.com", "gone@example.com"} {
		rec := postOutage(t, handleOutageSubscribe(db), `{"email":"`+email+`"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", email, rec.Code)
		}
		bodies = append(bodies, rec.Body.String())
	}
	if bodies[0] != bodies[1] || bodies[1] != bodies[2] {
		t.Errorf("answers differ by address: %q", bodies)
	}
}

func TestIntegrationOutageLinksRejectUnknownTokens(t *testing.T) {
	db := outageSubscribersDB(t)
	for name, h := range map[string]http.HandlerFunc{"confirm": handleOutageConfirm(db), "unsubscribe": handleOutageUnsubscribe(db)} {
		if rec := postOutage(t, h, `{"token":"nope"}`); rec.Code != http.StatusNotFound {
			t.Errorf("%s with an unknown token: status %d, want 404", name, rec.Code)
		}
	}
	if rec := postOutage(t, handleOutageSubscribe(db), `{"email":"not-an-email"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("an invalid address: status %d, want 400", rec.Code)
	}
}

// Spraying the form with fresh addresses must stop costing us confirmations
// once the hourly cap is reached: they share the SMTP account of password
// resets and alerts.
func TestIntegrationOutageConfirmationsAreCappedPerHour(t *testing.T) {
	db := outageSubscribersDB(t)
	if _, err := db.Exec(`
		INSERT INTO outage_subscribers (email, token, confirm_sent_at)
		SELECT 'spray' || i || '@example.com', md5(i::text), NOW() FROM generate_series(1, 300) i`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if sub := subscribe(t, db, "one-more@example.com"); sub.SendConfirmation {
		t.Error("past 300 confirmations in an hour, no more may be sent")
	}
	db.Exec(`UPDATE outage_subscribers SET confirm_sent_at = NOW() - INTERVAL '2 hours'`)
	if sub := subscribe(t, db, "next-hour@example.com"); !sub.SendConfirmation {
		t.Error("the cap is per hour: older sends must not block new ones")
	}
}

// The admin panel counts the waitlist: an unsubscribed address that had
// confirmed must leave the confirmed count, or the list looks bigger than it is.
func TestIntegrationOutageSnapshotCountsSubscribers(t *testing.T) {
	db := outageSubscribersDB(t)
	subscribe(t, db, "pending@example.com")
	confirmed := subscribe(t, db, "confirmed@example.com")
	gone := subscribe(t, db, "gone@example.com")
	for _, token := range []string{confirmed.Token, gone.Token} {
		if err := services.ConfirmOutageSubscription(db, token); err != nil {
			t.Fatalf("confirm: %v", err)
		}
	}
	if err := services.UnsubscribeFromOutages(db, gone.Token); err != nil {
		t.Fatalf("unsubscribe: %v", err)
	}
	snap, err := services.GetOutageSnapshot(db)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	want := services.OutageSubscriberCounts{Pending: 1, Confirmed: 1, Unsubscribed: 1}
	if snap.Subscribers != want {
		t.Errorf("got %+v, want %+v", snap.Subscribers, want)
	}
}
