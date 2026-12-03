package services

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// People paste anything into the box: the tool must take what a browser
// would, and refuse what is not a public website.
func TestSiteCheck_NormalizesWhatPeoplePaste(t *testing.T) {
	ok := map[string]string{
		"example.com":                 "https://example.com",
		"  http://example.com/a#top ": "http://example.com/a",
		"https://api.example.com/v1":  "https://api.example.com/v1",
	}
	for in, want := range ok {
		if got, err := NormalizeSiteURL(in); err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "localhost", "ftp://example.com", "https://user:pw@example.com", "https://" + strings.Repeat("a", 2100) + ".com"} {
		if _, err := NormalizeSiteURL(in); !errors.Is(err, ErrSiteCheckURLInvalid) {
			t.Errorf("%q must be refused, got %v", in, err)
		}
	}
}

// reachLoopback lets a test talk to its httptest server, which the strict client refuses.
func reachLoopback(t *testing.T) {
	t.Helper()
	strict := siteCheckClient
	siteCheckClient = func(timeout time.Duration) *http.Client { return &http.Client{Timeout: timeout} }
	t.Cleanup(func() { siteCheckClient = strict })
}

func TestSiteCheck_ReportsWhatTheServerAnswered(t *testing.T) {
	reachLoopback(t)
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	defer srv.Close()

	res, err := CheckSite(srv.URL)
	if err != nil || !res.Up || res.StatusCode != 200 {
		t.Fatalf("a 200 is up: %+v, %v", res, err)
	}
	// A 4xx still proves the server is there: "down" is for 5xx and no answer.
	status = http.StatusNotFound
	if res, _ = CheckSite(srv.URL); !res.Up {
		t.Errorf("a 404 means the site answered: %+v", res)
	}
	status = http.StatusServiceUnavailable
	if res, _ = CheckSite(srv.URL); res.Up || res.StatusCode != 503 {
		t.Errorf("a 503 is down: %+v", res)
	}
}

func TestSiteCheck_NamesWhyASiteIsUnreachable(t *testing.T) {
	reachLoopback(t)
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer tlsSrv.Close()
	if res, err := CheckSite(tlsSrv.URL); err != nil || res.Up || res.Failure != SiteCheckFailTLS {
		t.Errorf("an untrusted certificate is a TLS failure: %+v, %v", res, err)
	}
	// An expired certificate is the classic TLS outage, not a generic error.
	if got := siteCheckFailure(&tls.CertificateVerificationError{Err: x509.CertificateInvalidError{Reason: x509.Expired}}); got != SiteCheckFailTLS {
		t.Errorf("an expired certificate is a TLS failure, got %q", got)
	}
	loop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path+"x", http.StatusFound)
	}))
	defer loop.Close()
	// Browsers give up on a redirect loop: the site is broken, not up with a 302.
	if res, err := CheckSite(loop.URL); err != nil || res.Up || res.Failure != SiteCheckFailLoop {
		t.Errorf("a redirect loop is a failure: %+v, %v", res, err)
	}
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	url := closed.URL
	closed.Close()
	if res, err := CheckSite(url); err != nil || res.Up || res.Failure != SiteCheckFailRefused {
		t.Errorf("a closed port is refused: %+v, %v", res, err)
	}
}

// The tool is public and anonymous: it must never reach what sits behind the
// server, even on a self-hosted instance that left the private guard off.
func TestSiteCheck_RefusesPrivateTargets(t *testing.T) {
	t.Setenv("BLOCK_PRIVATE_TARGETS", "false")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	if _, err := CheckSite(srv.URL); !errors.Is(err, ErrSiteCheckPrivate) {
		t.Errorf("a loopback target must be refused, got %v", err)
	}
}

// Many visitors at once share one budget, so the tool cannot be turned into
// a way to aim our servers at a third party.
func TestSiteCheck_SharedBudgetCapsTheTotal(t *testing.T) {
	reachLoopback(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	siteCheckBudget.Lock()
	siteCheckBudget.window, siteCheckBudget.used = time.Now(), siteCheckGlobalPerMinute
	siteCheckBudget.Unlock()
	defer func() {
		siteCheckBudget.Lock()
		siteCheckBudget.used = 0
		siteCheckBudget.Unlock()
	}()
	if _, err := CheckSite(srv.URL); !errors.Is(err, ErrSiteCheckBusy) {
		t.Errorf("past the budget a check must be refused, got %v", err)
	}
}
