package services

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"

	"middle-monitor/backend/internal/netguard"
)

// Uptime Roast: a one-shot look at a public site, scored by fixed rules. The
// score never comes from the LLM, which only puts these facts into words.
const (
	roastMainTimeout  = 10 * time.Second
	roastProbeTimeout = 5 * time.Second
	roastMaxBody      = 512 << 10
	roastUserAgent    = "MiddleMonitorRoast/1.0 (+https://middlemonitor.io/roast)"
	// A roast sends up to three requests to the site and its status host.
	roastGlobalPerMinute = 40
)

// Test seams: tests reach loopback servers and fake DNS answers.
var (
	roastClient   = netguard.StrictHTTPClient
	roastLookupIP = net.DefaultResolver.LookupIPAddr
)

// RoastHeaders lists which security headers the page answered with.
type RoastHeaders struct {
	HSTS            bool `json:"hsts"`
	CSP             bool `json:"csp"`
	FrameProtection bool `json:"frame_protection"`
	NoSniff         bool `json:"nosniff"`
	ReferrerPolicy  bool `json:"referrer_policy"`
}

// RoastFacts is everything one roast measured.
type RoastFacts struct {
	URL           string        `json:"url"`
	FinalURL      string        `json:"final_url,omitempty"`
	Up            bool          `json:"up"`
	StatusCode    int           `json:"status_code,omitempty"`
	Failure       string        `json:"failure,omitempty"`
	ResponseMs    int64         `json:"response_ms"`
	TLS           *SiteCheckTLS `json:"tls,omitempty"`
	HTTPSRedirect bool          `json:"https_redirect"`
	Headers       RoastHeaders  `json:"headers"`
	ServerVersion string        `json:"server_version,omitempty"`
	Protocol      string        `json:"protocol,omitempty"`
	Compressed    bool          `json:"compressed"`
	IPv6          bool          `json:"ipv6"`
	StatusPage    string        `json:"status_page,omitempty"`
}

// RoastScorePart is one line of the score grid.
type RoastScorePart struct {
	Key    string `json:"key"`
	Points int    `json:"points"`
	Max    int    `json:"max"`
}

var roastBudget = struct {
	sync.Mutex
	window time.Time
	used   int
}{}

func takeRoastBudget(now time.Time) bool {
	roastBudget.Lock()
	defer roastBudget.Unlock()
	if now.Sub(roastBudget.window) >= time.Minute {
		roastBudget.window, roastBudget.used = now, 0
	}
	if roastBudget.used >= roastGlobalPerMinute {
		return false
	}
	roastBudget.used++
	return true
}

func giveBackRoastBudget() {
	roastBudget.Lock()
	defer roastBudget.Unlock()
	if roastBudget.used > 0 {
		roastBudget.used--
	}
}

// RunRoastChecks measures a public site for a roast.
func RunRoastChecks(ctx context.Context, rawURL string) (*RoastFacts, error) {
	target, err := NormalizeSiteURL(rawURL)
	if err != nil {
		return nil, err
	}
	if !takeRoastBudget(time.Now()) {
		return nil, ErrSiteCheckBusy
	}
	u, _ := neturl.Parse(target)
	facts := &RoastFacts{URL: target}
	body, err := measureRoastSite(ctx, u, facts)
	// A bare name was tried over https first; a site that only speaks http is
	// slow to secure, not down.
	if err == nil && !strings.Contains(rawURL, "://") && plainHTTPMayAnswer(facts.Failure) {
		u.Scheme = "http"
		facts = &RoastFacts{URL: u.String()}
		body, err = measureRoastSite(ctx, u, facts)
	}
	if errors.Is(err, netguard.ErrPrivateTarget) {
		giveBackRoastBudget()
		return nil, ErrSiteCheckPrivate
	}
	if facts.Up {
		facts.StatusPage = findStatusPage(ctx, u, body)
	}
	return facts, nil
}

func plainHTTPMayAnswer(failure string) bool {
	return failure == SiteCheckFailRefused || failure == SiteCheckFailTLS || failure == SiteCheckFailOther
}

// measureRoastSite fetches the page while the IPv6 and redirect probes run alongside.
func measureRoastSite(ctx context.Context, u *neturl.URL, facts *RoastFacts) ([]byte, error) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		facts.IPv6 = hasIPv6(ctx, u.Hostname())
	}()
	go func() {
		defer wg.Done()
		if u.Scheme == "https" {
			facts.HTTPSRedirect = redirectsToHTTPS(ctx, u)
		}
	}()
	body, err := fetchRoastPage(ctx, u.String(), facts)
	wg.Wait()
	return body, err
}

// fetchRoastPage fills the page facts and returns the start of the HTML body.
func fetchRoastPage(ctx context.Context, target string, facts *RoastFacts) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, ErrSiteCheckURLInvalid
	}
	req.Header.Set("User-Agent", roastUserAgent)
	req.Header.Set("Accept", "text/html,*/*")
	// Set explicitly so the transport keeps Content-Encoding instead of hiding it.
	req.Header.Set("Accept-Encoding", "gzip")

	client := roastClient(roastMainTimeout)
	client.CheckRedirect = func(_ *http.Request, via []*http.Request) error {
		if len(via) >= siteCheckMaxRedirect {
			return errSiteCheckRedirectLoop
		}
		return nil
	}
	start := time.Now()
	resp, err := client.Do(req)
	facts.ResponseMs = time.Since(start).Milliseconds()
	if err != nil {
		if errors.Is(err, netguard.ErrPrivateTarget) {
			return nil, err
		}
		facts.Failure = siteCheckFailure(err)
		return nil, nil
	}
	defer resp.Body.Close()

	facts.StatusCode = resp.StatusCode
	facts.Up = resp.StatusCode < 500
	facts.Protocol = resp.Proto
	if final := resp.Request.URL.String(); final != target {
		facts.FinalURL = final
	}
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		cert := resp.TLS.PeerCertificates[0]
		facts.TLS = &SiteCheckTLS{
			Issuer:    cert.Issuer.CommonName,
			ExpiresAt: cert.NotAfter.UTC(),
			DaysLeft:  int(time.Until(cert.NotAfter).Hours() / 24),
		}
	}
	h := resp.Header
	facts.Headers = RoastHeaders{
		HSTS:            h.Get("Strict-Transport-Security") != "",
		CSP:             h.Get("Content-Security-Policy") != "",
		FrameProtection: h.Get("X-Frame-Options") != "" || strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors"),
		NoSniff:         strings.EqualFold(strings.TrimSpace(h.Get("X-Content-Type-Options")), "nosniff"),
		ReferrerPolicy:  h.Get("Referrer-Policy") != "",
	}
	facts.ServerVersion = serverVersion(h.Get("Server"))
	facts.Compressed = strings.EqualFold(h.Get("Content-Encoding"), "gzip")

	var reader io.Reader = io.LimitReader(resp.Body, roastMaxBody)
	if facts.Compressed {
		gz, err := gzip.NewReader(reader)
		if err != nil {
			return nil, nil
		}
		defer gz.Close()
		reader = io.LimitReader(gz, roastMaxBody)
	}
	body, _ := io.ReadAll(reader)
	return body, nil
}

var serverVersionPattern = regexp.MustCompile(`[A-Za-z][\w.-]*/\d[\w.]*`)

// serverVersion keeps a Server header only when it gives away a version number.
func serverVersion(server string) string {
	return serverVersionPattern.FindString(server)
}

func hasIPv6(ctx context.Context, host string) bool {
	ctx, cancel := context.WithTimeout(ctx, roastProbeTimeout)
	defer cancel()
	addrs, err := roastLookupIP(ctx, host)
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if a.IP.To4() == nil {
			return true
		}
	}
	return false
}

// redirectsToHTTPS asks the plain-http address and reports whether it sends visitors to https.
func redirectsToHTTPS(ctx context.Context, u *neturl.URL) bool {
	plain := neturl.URL{Scheme: "http", Host: u.Hostname(), Path: "/"}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, plain.String(), nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", roastUserAgent)
	client := roastClient(roastProbeTimeout)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	loc, err := resp.Location()
	return err == nil && resp.StatusCode >= 300 && resp.StatusCode < 400 && loc.Scheme == "https"
}

var hrefPattern = regexp.MustCompile(`(?i)href\s*=\s*["']([^"'#]+)["']`)

// findStatusPage looks for a status page linked from the page, then at status.<domain>.
func findStatusPage(ctx context.Context, u *neturl.URL, body []byte) string {
	for _, m := range hrefPattern.FindAllSubmatch(body, -1) {
		link, err := u.Parse(strings.TrimSpace(string(m[1])))
		if err != nil || (link.Scheme != "http" && link.Scheme != "https") {
			continue
		}
		host := strings.ToLower(link.Hostname())
		if strings.HasPrefix(host, "status.") || strings.HasSuffix(host, ".statuspage.io") ||
			(host == strings.ToLower(u.Hostname()) && strings.TrimSuffix(link.Path, "/") == "/status") {
			return link.String()
		}
	}
	domain, err := publicsuffix.EffectiveTLDPlusOne(u.Hostname())
	if err != nil {
		return ""
	}
	candidate := "https://status." + domain + "/"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, candidate, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", roastUserAgent)
	resp, err := roastClient(roastProbeTimeout).Do(req)
	if err != nil {
		return ""
	}
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return ""
	}
	return candidate
}

// ScoreRoast applies the fixed grid to the facts: 100 points in all.
func ScoreRoast(f RoastFacts) (int, []RoastScorePart) {
	answered := f.Up && f.StatusCode < 400
	parts := []RoastScorePart{
		{Key: "up", Max: 25, Points: pointsIf(answered, 25)},
		{Key: "response_time", Max: 15, Points: responseTimePoints(f)},
		{Key: "tls", Max: 15, Points: tlsPoints(f)},
		{Key: "security_headers", Max: 15, Points: headerPoints(f.Headers)},
		{Key: "status_page", Max: 10, Points: pointsIf(f.StatusPage != "", 10)},
		{Key: "https_redirect", Max: 5, Points: pointsIf(f.HTTPSRedirect, 5)},
		{Key: "ipv6", Max: 5, Points: pointsIf(f.IPv6, 5)},
		{Key: "http2", Max: 5, Points: pointsIf(f.Protocol == "HTTP/2.0" || f.Protocol == "HTTP/3.0", 5)},
		{Key: "compression", Max: 5, Points: pointsIf(f.Compressed, 5)},
	}
	return sumParts(parts), parts
}

func pointsIf(ok bool, points int) int {
	if ok {
		return points
	}
	return 0
}

func sumParts(parts []RoastScorePart) int {
	total := 0
	for _, p := range parts {
		total += p.Points
	}
	return total
}

func responseTimePoints(f RoastFacts) int {
	switch {
	case !f.Up:
		return 0
	case f.ResponseMs < 300:
		return 15
	case f.ResponseMs < 800:
		return 10
	case f.ResponseMs < 1500:
		return 5
	}
	return 0
}

func tlsPoints(f RoastFacts) int {
	switch {
	case f.TLS == nil:
		return 0
	case f.TLS.DaysLeft > 30:
		return 15
	case f.TLS.DaysLeft >= 14:
		return 8
	case f.TLS.DaysLeft >= 0:
		return 3
	}
	return 0
}

func headerPoints(h RoastHeaders) int {
	return pointsIf(h.HSTS, 4) + pointsIf(h.CSP, 4) + pointsIf(h.FrameProtection, 3) +
		pointsIf(h.NoSniff, 2) + pointsIf(h.ReferrerPolicy, 2)
}

// RoastEnabled turns Uptime Roast on (ROAST_ENABLED=true): a self-hosted
// instance has no use for a public tool that watches strangers' sites.
func RoastEnabled() bool {
	return os.Getenv("ROAST_ENABLED") == "true"
}
