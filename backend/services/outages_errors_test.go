package services

import (
	"testing"
	"time"
)

// The public page shows why a service failed, but only through a fixed
// vocabulary: raw messages can carry our own network's addresses.
func TestOutageErrorReason_MapsRealMessagesToPublicReasons(t *testing.T) {
	cases := []struct {
		message string
		reason  string
		status  int
	}{
		{"HTTP status: 503 (expected 401)", OutageReasonHTTPStatus, 503},
		{"HTTP status: 502", OutageReasonHTTPStatus, 502},
		{`HTTP error: Get "https://sentry.io/api/0/": http2: timeout awaiting response headers`, OutageReasonTimeout, 0},
		{`HTTP error: Get "https://x.example/": context deadline exceeded (Client.Timeout exceeded while awaiting headers)`, OutageReasonTimeout, 0},
		{`HTTP error: Get "https://x.example/": dial tcp: lookup x.example on 192.168.1.131:53: read udp 192.168.1.20:5353->192.168.1.131:53: i/o timeout`, OutageReasonDNS, 0},
		{`HTTP error: Get "https://x.example/": dial tcp: lookup x.example: no such host`, OutageReasonDNS, 0},
		{`HTTP error: Get "https://x.example/": tls: failed to verify certificate: x509: certificate has expired`, OutageReasonTLS, 0},
		{`HTTP error: Get "https://x.example/": dial tcp 203.0.113.7:443: connect: connection refused`, OutageReasonRefused, 0},
		{`HTTP error: Get "https://x.example/": read tcp 10.0.0.2:51234->203.0.113.7:443: read: connection reset by peer`, OutageReasonReset, 0},
		{`HTTP error: Get "https://x.example/": EOF`, OutageReasonReset, 0},
		{"HTTP body does not contain \"ok\"", OutageReasonOther, 0},
	}
	for _, c := range cases {
		reason, status := OutageErrorReason(c.message)
		if reason != c.reason || status != c.status {
			t.Errorf("%q: got %s %d, want %s %d", c.message, reason, status, c.reason, c.status)
		}
	}
}

// A throttled probe would otherwise publish an outage the service never had.
func TestOutageRateLimited_OnlyA429(t *testing.T) {
	if !OutageRateLimited("HTTP status: 429 (expected 401)") {
		t.Error("a 429 is the target throttling us, not the target down")
	}
	for _, m := range []string{"HTTP status: 503 (expected 401)", "HTTP status: 4290", "HTTP error: timeout", ""} {
		if OutageRateLimited(m) {
			t.Errorf("%q is a real failure of the target", m)
		}
	}
}

// Errors explain an outage we published: a blip before it or a failure after
// it ended must not inflate its count.
func TestOutageErrors_CountOnlyInsideTheOutage(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 14, 0, 0, 0, time.UTC)
	changes := []PublicOutageChange{
		{At: t0.Add(-time.Hour), State: MeasuredUp},
		{At: t0, State: MeasuredOutage},
		{At: t0.Add(10 * time.Minute), State: MeasuredUp},
	}
	failures := []struct {
		at      time.Time
		message string
	}{
		{t0.Add(-30 * time.Minute), "HTTP status: 500"},
		{t0, "HTTP status: 503 (expected 401)"},
		{t0.Add(time.Minute), "HTTP status: 503 (expected 401)"},
		{t0.Add(2 * time.Minute), `HTTP error: Get "https://x.example/": http2: timeout awaiting response headers`},
		{t0.Add(3 * time.Minute), "HTTP status: 503 (expected 401)"},
		{t0.Add(10 * time.Minute), "HTTP status: 500"},
	}
	for _, f := range failures {
		if c := outageChangeAt(changes, f.at); c != nil {
			c.addError(f.message)
		}
	}
	svc := []PublicOutageService{{Measured: changes}}
	sortOutageErrors(svc)

	if len(changes[0].Errors) != 0 || len(changes[2].Errors) != 0 {
		t.Errorf("up periods carry no errors: %+v / %+v", changes[0].Errors, changes[2].Errors)
	}
	got := changes[1].Errors
	want := []PublicOutageError{{Reason: OutageReasonHTTPStatus, Status: 503, Count: 3}, {Reason: OutageReasonTimeout, Count: 1}}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("error %d: got %+v, want %+v (most frequent first)", i, got[i], want[i])
		}
	}
}
