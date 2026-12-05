package services

import (
	"compress/gzip"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"strings"
	"testing"
	"time"
)

// The grid is the promise on the page: a site that does everything right gets
// exactly 100, so a missing point always maps to something the visitor can fix.
func TestScoreRoastPerfectSiteGetsEveryPoint(t *testing.T) {
	f := RoastFacts{
		Up: true, StatusCode: 200, ResponseMs: 120,
		TLS:           &SiteCheckTLS{DaysLeft: 80},
		HTTPSRedirect: true,
		Headers:       RoastHeaders{HSTS: true, CSP: true, FrameProtection: true, NoSniff: true, ReferrerPolicy: true},
		Protocol:      "HTTP/2.0", Compressed: true, IPv6: true, StatusPage: "https://status.example.com/",
	}
	score, parts := ScoreRoast(f)
	if score != 100 {
		t.Fatalf("perfect site scored %d: %+v", score, parts)
	}
	max := 0
	for _, p := range parts {
		max += p.Max
	}
	if max != 100 {
		t.Fatalf("grid adds up to %d, the page promises 100", max)
	}
}

// A certificate about to expire is the classic self-inflicted outage: it must
// cost points even though the site works today.
func TestScoreRoastPunishesCertificateAboutToExpire(t *testing.T) {
	healthy := RoastFacts{Up: true, StatusCode: 200, TLS: &SiteCheckTLS{DaysLeft: 60}}
	expiring := RoastFacts{Up: true, StatusCode: 200, TLS: &SiteCheckTLS{DaysLeft: 9}}
	a, _ := ScoreRoast(healthy)
	b, _ := ScoreRoast(expiring)
	if a-b != 12 {
		t.Fatalf("9 days left should cost 12 of the 15 TLS points, cost %d", a-b)
	}
}

// A site that does not answer must not collect the reachability or speed
// points, whatever its response time was before the failure.
func TestScoreRoastDownSiteLosesReachabilityAndSpeed(t *testing.T) {
	_, parts := ScoreRoast(RoastFacts{Up: false, Failure: SiteCheckFailTimeout, ResponseMs: 50})
	for _, p := range parts {
		if (p.Key == "up" || p.Key == "response_time") && p.Points != 0 {
			t.Fatalf("down site kept %d points for %s", p.Points, p.Key)
		}
	}
}

// fakeRoastNetwork serves the roasted page over TLS and answers the plain-http
// probe, which always targets port 80 of the host, from a second server.
func fakeRoastNetwork(t *testing.T, page http.HandlerFunc, plain http.HandlerFunc) *httptest.Server {
	t.Helper()
	tlsSrv := httptest.NewTLSServer(page)
	plainSrv := httptest.NewServer(plain)
	t.Cleanup(tlsSrv.Close)
	t.Cleanup(plainSrv.Close)
	plainAddr := plainSrv.Listener.Addr().String()

	base := tlsSrv.Client().Transport.(*http.Transport).Clone()
	base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if strings.HasSuffix(addr, ":80") {
			addr = plainAddr
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	origClient, origLookup := roastClient, roastLookupIP
	roastClient = func(timeout time.Duration) *http.Client {
		return &http.Client{Timeout: timeout, Transport: base}
	}
	roastLookupIP = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("2001:db8::1")}}, nil
	}
	t.Cleanup(func() { roastClient, roastLookupIP = origClient, origLookup })
	return tlsSrv
}

// Each fact the roast quotes must come from the real answer: headers, gzip,
// version leak, status link and the http-to-https redirect.
func TestRunRoastChecksReadsTheRealAnswer(t *testing.T) {
	srv := fakeRoastNetwork(t,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Strict-Transport-Security", "max-age=63072000")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Server", "nginx/1.18.0 (Ubuntu)")
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			_, _ = gz.Write([]byte(`<html><a href="https://status.example.com">Status</a></html>`))
			_ = gz.Close()
		},
		func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://"+r.Host+"/", http.StatusMovedPermanently)
		})

	facts, err := RunRoastChecks(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("roast: %v", err)
	}
	if !facts.Up || facts.StatusCode != 200 || facts.TLS == nil {
		t.Fatalf("page not read: %+v", facts)
	}
	if !facts.Headers.HSTS || !facts.Headers.NoSniff || facts.Headers.CSP || facts.Headers.FrameProtection {
		t.Errorf("headers misread: %+v", facts.Headers)
	}
	if !facts.Compressed {
		t.Error("gzip answer not seen as compressed")
	}
	if facts.ServerVersion != "nginx/1.18.0" {
		t.Errorf("server version = %q", facts.ServerVersion)
	}
	if facts.StatusPage != "https://status.example.com" {
		t.Errorf("status page link in a gzip body not found: %q", facts.StatusPage)
	}
	if !facts.HTTPSRedirect {
		t.Error("http redirect to https not seen")
	}
	if !facts.IPv6 {
		t.Error("AAAA answer not seen")
	}
}

// A redirect that stays on plain http is the mistake the check exists for.
func TestRunRoastChecksPlainRedirectIsNotHTTPS(t *testing.T) {
	srv := fakeRoastNetwork(t,
		func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) },
		func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://"+r.Host+"/home", http.StatusFound)
		})
	facts, err := RunRoastChecks(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("roast: %v", err)
	}
	if facts.HTTPSRedirect {
		t.Fatal("redirect to http counted as an https redirect")
	}
	if facts.StatusPage != "" {
		t.Fatalf("no status page here, got %q", facts.StatusPage)
	}
}

func TestServerVersionKeepsOnlyVersionedHeaders(t *testing.T) {
	for in, want := range map[string]string{
		"nginx":                  "",
		"cloudflare":             "",
		"Apache/2.4.41 (Ubuntu)": "Apache/2.4.41",
		"nginx/1.18.0":           "nginx/1.18.0",
	} {
		if got := serverVersion(in); got != want {
			t.Errorf("serverVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFindStatusPageAcceptsSameSiteStatusPath(t *testing.T) {
	u, _ := neturl.Parse("https://example.com/")
	got := findStatusPage(context.Background(), u, []byte(`<a href="/status/">Status</a>`))
	if got != "https://example.com/status/" {
		t.Fatalf("got %q", got)
	}
}

// A run of failed checks is one outage, however many samples it spans: the
// weekly roast must not turn one 20-minute outage into four.
func TestSummarizeRoastWeekCountsRunsAsOneOutage(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var samples []RoastSample
	for i := 0; i < 100; i++ {
		failed := (i >= 10 && i < 14) || i == 50
		samples = append(samples, RoastSample{At: start.Add(time.Duration(i) * 5 * time.Minute), Failed: failed, LatencyMs: float64(100 + i)})
	}
	// Results arrive in any order from the database.
	samples[0], samples[99] = samples[99], samples[0]
	w := SummarizeRoastWeek(samples, 5*time.Minute)
	if w.Incidents != 2 || w.Failures != 5 {
		t.Fatalf("incidents=%d failures=%d, want 2 and 5", w.Incidents, w.Failures)
	}
	if w.LongestIncidentMin != 20 {
		t.Fatalf("longest outage = %d min, want 20", w.LongestIncidentMin)
	}
	if w.UptimePct != 95 {
		t.Fatalf("uptime = %v, want 95", w.UptimePct)
	}
	if w.MaxMs != 199 {
		t.Fatalf("worst latency = %d, failed samples must not count", w.MaxMs)
	}
}

// No samples means the check never ran: the roast must say nothing rather
// than grade a site on data we do not have.
func TestEmptyWeekScoresZeroAndClaimsNothing(t *testing.T) {
	w := SummarizeRoastWeek(nil, 5*time.Minute)
	if score, _ := ScoreRoastWeek(w); score != 0 {
		t.Fatalf("empty week scored %d", score)
	}
	text := RoastFallbackText(&Roast{Kind: RoastKindWeek, Week: &w})
	if strings.Contains(text, "uptime") || strings.Contains(text, "%") {
		t.Fatalf("fallback quoted figures it does not have: %q", text)
	}
}

// The canned roast quotes only measured values, in the tone asked for.
func TestRoastFallbackQuotesMeasuredValues(t *testing.T) {
	f := RoastFacts{Up: true, StatusCode: 200, ResponseMs: 1400, TLS: &SiteCheckTLS{DaysLeft: 9}}
	spicy := RoastFallbackText(&Roast{Facts: &f})
	polite := RoastFallbackText(&Roast{Facts: &f, Polite: true})
	for _, text := range []string{spicy, polite} {
		if !strings.Contains(text, "1400 ms") || !strings.Contains(text, "9 days") {
			t.Errorf("measured values missing: %q", text)
		}
	}
	if spicy == polite {
		t.Error("polite mode gave the spicy text")
	}
}

// A site that lost points must never be told it is flawless: the canned roast
// names whatever cost points, however small.
func TestRoastFallbackNamesEveryLostPoint(t *testing.T) {
	f := RoastFacts{
		Up: true, StatusCode: 200, ResponseMs: 599, TLS: &SiteCheckTLS{DaysLeft: 78},
		Headers:  RoastHeaders{HSTS: true, CSP: true, FrameProtection: true, NoSniff: true, ReferrerPolicy: true},
		Protocol: "HTTP/2.0", Compressed: true, IPv6: true, StatusPage: "https://example.com/status",
	}
	text := RoastFallbackText(&Roast{Facts: &f})
	if strings.Contains(text, "nothing to burn") {
		t.Fatalf("site with lost points told it is flawless: %q", text)
	}
	if !strings.Contains(text, "599 ms") || !strings.Contains(text, "https") {
		t.Fatalf("lost points not named: %q", text)
	}
}

// A bare name is tried over https first; a site that only speaks http must be
// roasted for its missing TLS, not reported as down.
func TestRunRoastChecksFallsBackToPlainHTTPForBareNames(t *testing.T) {
	fakeRoastNetwork(t,
		func(w http.ResponseWriter, r *http.Request) {},
		func(w http.ResponseWriter, r *http.Request) {})
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("hello")) }))
	defer plain.Close()

	bare := strings.TrimPrefix(plain.URL, "http://")
	facts, err := RunRoastChecks(context.Background(), bare)
	if err != nil {
		t.Fatalf("roast: %v", err)
	}
	if !facts.Up || facts.TLS != nil || !strings.HasPrefix(facts.URL, "http://") {
		t.Fatalf("http-only site misread: %+v", facts)
	}
	if text := RoastFallbackText(&Roast{Facts: facts}); !strings.Contains(text, "HTTPS") {
		t.Fatalf("missing TLS not roasted: %q", text)
	}
	// Typed with https on purpose, a TLS failure is the answer: no silent downgrade.
	explicit, err := RunRoastChecks(context.Background(), "https://"+bare)
	if err != nil {
		t.Fatalf("roast: %v", err)
	}
	if explicit.Up || explicit.Failure == "" {
		t.Fatalf("explicit https downgraded to http: %+v", explicit)
	}
}
