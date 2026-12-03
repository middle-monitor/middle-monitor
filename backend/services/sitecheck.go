package services

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"middle-monitor/backend/internal/netguard"
)

// Public "is it down?" tool: one GET from our servers, the way a check would see it.
const (
	siteCheckTimeout     = 10 * time.Second
	siteCheckMaxURL      = 2048
	siteCheckMaxRedirect = 10
	// Every visitor shares this budget: the tool must not become a way to aim
	// our servers at someone else's.
	siteCheckGlobalPerMinute = 120
)

// Why a site could not be reached, as the page explains it.
const (
	SiteCheckFailDNS     = "dns"
	SiteCheckFailTimeout = "timeout"
	SiteCheckFailRefused = "refused"
	SiteCheckFailTLS     = "tls"
	SiteCheckFailLoop    = "redirects"
	SiteCheckFailOther   = "error"
)

// siteCheckClient is a variable so tests can reach their loopback servers.
var siteCheckClient = netguard.StrictHTTPClient

// SiteCheckTLS describes the certificate the site presented.
type SiteCheckTLS struct {
	Issuer    string    `json:"issuer"`
	ExpiresAt time.Time `json:"expires_at"`
	DaysLeft  int       `json:"days_left"`
}

// SiteCheckResult is what one check saw. Up means the server answered below 500.
type SiteCheckResult struct {
	URL        string        `json:"url"`
	FinalURL   string        `json:"final_url,omitempty"`
	CheckedAt  time.Time     `json:"checked_at"`
	Up         bool          `json:"up"`
	StatusCode int           `json:"status_code,omitempty"`
	ResponseMs int64         `json:"response_ms"`
	Failure    string        `json:"failure,omitempty"`
	TLS        *SiteCheckTLS `json:"tls,omitempty"`
}

// NormalizeSiteURL accepts what people paste ("example.com", "https://x/y") and returns an http(s) URL.
func NormalizeSiteURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > siteCheckMaxURL {
		return "", ErrSiteCheckURLInvalid
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := neturl.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", ErrSiteCheckURLInvalid
	}
	// A bare word is not a site; this also keeps "localhost" out before any lookup.
	if !strings.Contains(u.Hostname(), ".") && net.ParseIP(u.Hostname()) == nil {
		return "", ErrSiteCheckURLInvalid
	}
	u.Fragment = ""
	return u.String(), nil
}

var siteCheckBudget = struct {
	sync.Mutex
	window time.Time
	used   int
}{}

func giveBackSiteCheckBudget() {
	siteCheckBudget.Lock()
	defer siteCheckBudget.Unlock()
	if siteCheckBudget.used > 0 {
		siteCheckBudget.used--
	}
}

func takeSiteCheckBudget(now time.Time) bool {
	siteCheckBudget.Lock()
	defer siteCheckBudget.Unlock()
	if now.Sub(siteCheckBudget.window) >= time.Minute {
		siteCheckBudget.window, siteCheckBudget.used = now, 0
	}
	if siteCheckBudget.used >= siteCheckGlobalPerMinute {
		return false
	}
	siteCheckBudget.used++
	return true
}

// CheckSite fetches the URL once from this server and reports what it saw.
func CheckSite(rawURL string) (*SiteCheckResult, error) {
	target, err := NormalizeSiteURL(rawURL)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if !takeSiteCheckBudget(now) {
		return nil, ErrSiteCheckBusy
	}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, ErrSiteCheckURLInvalid
	}
	req.Header.Set("User-Agent", "MiddleMonitorCheck/1.0 (+https://middlemonitor.io/is-it-down)")

	client := siteCheckClient(siteCheckTimeout)
	// A browser gives up on a redirect loop too: that is an outage, not an answer.
	client.CheckRedirect = func(_ *http.Request, via []*http.Request) error {
		if len(via) >= siteCheckMaxRedirect {
			return errSiteCheckRedirectLoop
		}
		return nil
	}

	result := &SiteCheckResult{URL: target, CheckedAt: now}
	start := time.Now()
	resp, err := client.Do(req)
	result.ResponseMs = time.Since(start).Milliseconds()
	if err != nil {
		if errors.Is(err, netguard.ErrPrivateTarget) {
			// Nothing left the server: the shared budget is for outbound checks.
			giveBackSiteCheckBudget()
			return nil, ErrSiteCheckPrivate
		}
		result.Failure = siteCheckFailure(err)
		return result, nil
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))

	result.StatusCode = resp.StatusCode
	result.Up = resp.StatusCode < 500
	if final := resp.Request.URL.String(); final != target {
		result.FinalURL = final
	}
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		cert := resp.TLS.PeerCertificates[0]
		result.TLS = &SiteCheckTLS{
			Issuer:    cert.Issuer.CommonName,
			ExpiresAt: cert.NotAfter.UTC(),
			DaysLeft:  int(cert.NotAfter.Sub(now).Hours() / 24),
		}
	}
	return result, nil
}

func siteCheckFailure(err error) string {
	var dnsErr *net.DNSError
	var netErr net.Error
	var verifyErr *tls.CertificateVerificationError
	var certErr x509.CertificateInvalidError
	var unknownAuth x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	switch {
	case errors.Is(err, errSiteCheckRedirectLoop):
		return SiteCheckFailLoop
	case errors.As(err, &dnsErr):
		return SiteCheckFailDNS
	case errors.As(err, &verifyErr), errors.As(err, &certErr), errors.As(err, &unknownAuth), errors.As(err, &hostErr):
		return SiteCheckFailTLS
	case errors.As(err, &netErr) && netErr.Timeout():
		return SiteCheckFailTimeout
	case errors.Is(err, syscall.ECONNREFUSED):
		return SiteCheckFailRefused
	}
	return SiteCheckFailOther
}
