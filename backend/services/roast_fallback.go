package services

import (
	"fmt"
	"strings"
)

// roastFallbackMaxLines keeps the canned roast as short as the LLM one.
const roastFallbackMaxLines = 4

// RoastFallbackText writes a roast from fixed sentences, for when no LLM can.
func RoastFallbackText(r *Roast) string {
	var lines []string
	switch {
	case r.Week != nil:
		lines = weekFallbackLines(*r.Week, r.Polite)
	case r.Facts != nil:
		lines = instantFallbackLines(*r.Facts, r.Polite)
	}
	if len(lines) > roastFallbackMaxLines {
		lines = lines[:roastFallbackMaxLines]
	}
	if len(lines) == 0 {
		lines = []string{pick(r.Polite,
			"Everything we measured looks solid. Nicely done.",
			"We came to roast and found nothing to burn. Annoying, honestly.")}
	}
	return strings.Join(lines, " ")
}

func pick(polite bool, politeLine, spicyLine string) string {
	if polite {
		return politeLine
	}
	return spicyLine
}

func instantFallbackLines(f RoastFacts, polite bool) []string {
	var lines []string
	if !f.Up || f.StatusCode >= 400 {
		reason := RoastFailureText(f.Failure)
		if reason == "" {
			reason = fmt.Sprintf("HTTP %d", f.StatusCode)
		}
		lines = append(lines, pick(polite,
			fmt.Sprintf("We could not get a healthy answer from the site (%s).", reason),
			fmt.Sprintf("We knocked and got %s. Bold strategy, hiding the whole site.", reason)))
	}
	switch {
	case f.Up && f.ResponseMs >= 800:
		lines = append(lines, pick(polite,
			fmt.Sprintf("Responses take %d ms, which visitors will feel.", f.ResponseMs),
			fmt.Sprintf("%d ms to answer. That is not a load time, that is a coffee break.", f.ResponseMs)))
	case f.Up && f.ResponseMs >= 300:
		lines = append(lines, pick(polite,
			fmt.Sprintf("Responses take %d ms; under 300 ms would feel instant.", f.ResponseMs),
			fmt.Sprintf("%d ms to answer. Not slow, just thinking about it.", f.ResponseMs)))
	}
	if f.Up && f.TLS == nil {
		lines = append(lines, pick(polite,
			"The site is served over plain http, without TLS.",
			"No HTTPS at all. Every password typed here travels on a postcard."))
	}
	if f.TLS != nil && f.TLS.DaysLeft < 14 {
		lines = append(lines, pick(polite,
			fmt.Sprintf("The TLS certificate expires in %d days, so renew it soon.", f.TLS.DaysLeft),
			fmt.Sprintf("Your certificate expires in %d days. Living on the edge, we see.", f.TLS.DaysLeft)))
	}
	if missing := missingHeaders(f.Headers); len(missing) > 0 && f.Up {
		lines = append(lines, pick(polite,
			"Missing security headers: "+strings.Join(missing, ", ")+".",
			"No "+strings.Join(missing, ", no ")+": your security headers are on vacation."))
	}
	if f.StatusPage == "" && f.Up {
		lines = append(lines, pick(polite,
			"There is no status page to tell users when something breaks.",
			"No status page either, so when it breaks, your users find out first."))
	}
	if f.TLS != nil && !f.HTTPSRedirect {
		lines = append(lines, pick(polite,
			"Plain http does not redirect to https.",
			"Type the address without https and you get the plain-text version. Retro."))
	}
	if f.Up && !f.Compressed {
		lines = append(lines, pick(polite,
			"The page is served without compression.",
			"No compression: every visitor downloads the full-fat version."))
	}
	if f.Up && !f.IPv6 {
		lines = append(lines, pick(polite,
			"The site has no IPv6 address.",
			"No IPv6 either. It is not 2005, but your DNS thinks it is."))
	}
	if f.ServerVersion != "" {
		lines = append(lines, pick(polite,
			fmt.Sprintf("The Server header reveals %s; consider hiding the version.", f.ServerVersion),
			fmt.Sprintf("Your Server header announces %s to anyone who asks. Very generous.", f.ServerVersion)))
	}
	return lines
}

// RoastFailureText names a failure the way a sentence quotes it.
func RoastFailureText(failure string) string {
	return map[string]string{
		SiteCheckFailDNS:     "a DNS error",
		SiteCheckFailTimeout: "a timeout",
		SiteCheckFailRefused: "a refused connection",
		SiteCheckFailTLS:     "a TLS error",
		SiteCheckFailLoop:    "a redirect loop",
		SiteCheckFailOther:   "a connection error",
	}[failure]
}

func missingHeaders(h RoastHeaders) []string {
	var missing []string
	if !h.HSTS {
		missing = append(missing, "HSTS")
	}
	if !h.CSP {
		missing = append(missing, "CSP")
	}
	if !h.FrameProtection {
		missing = append(missing, "frame protection")
	}
	return missing
}

func weekFallbackLines(w RoastWeek, polite bool) []string {
	if w.Samples == 0 {
		return []string{"We have no results for this week, so there is nothing fair to say."}
	}
	var lines []string
	lines = append(lines, fmt.Sprintf("%.2f%% uptime over %d checks.", w.UptimePct, w.Samples))
	if w.Incidents > 0 {
		lines = append(lines, pick(polite,
			fmt.Sprintf("We saw %d outages, the longest about %d minutes.", w.Incidents, w.LongestIncidentMin),
			fmt.Sprintf("%d outages, the longest about %d minutes. Nobody told you, did they?", w.Incidents, w.LongestIncidentMin)))
	}
	if w.Samples > w.Failures && w.P95Ms >= 800 {
		lines = append(lines, pick(polite,
			fmt.Sprintf("The slowest 5%% of responses took %d ms or more.", w.P95Ms),
			fmt.Sprintf("Your p95 is %d ms. The other 95%% are just less slow.", w.P95Ms)))
	}
	if w.Incidents == 0 {
		lines = append(lines, pick(polite,
			"No outage all week. Well done.",
			"Not a single outage. We are disappointed, and a little impressed."))
	}
	return lines
}
