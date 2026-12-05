package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"middle-monitor/backend/services"
)

// The roast endpoint is public: past this many LLM calls an hour, everyone
// gets the canned roast instead of a bill.
const (
	roastLLMHourlyCap = 300
	roastLLMTimeout   = 20 * time.Second
	roastMaxChars     = 700
)

var roastLLMBudget = struct {
	sync.Mutex
	window time.Time
	used   int
}{}

func takeRoastLLMBudget(now time.Time) bool {
	roastLLMBudget.Lock()
	defer roastLLMBudget.Unlock()
	if now.Sub(roastLLMBudget.window) >= time.Hour {
		roastLLMBudget.window, roastLLMBudget.used = now, 0
	}
	if roastLLMBudget.used >= roastLLMHourlyCap {
		return false
	}
	roastLLMBudget.used++
	return true
}

func roastLLMConfigured() bool {
	return os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("ANTHROPIC_API_KEY") != ""
}

// roastCompletion is a variable so tests can stand in for the LLM.
var roastCompletion = callChatCompletion

// writeRoastText puts a roast's facts into words, falling back to fixed sentences.
func writeRoastText(ctx context.Context, r *services.Roast) string {
	if !roastLLMConfigured() || !takeRoastLLMBudget(time.Now()) {
		return services.RoastFallbackText(r)
	}
	ctx, cancel := context.WithTimeout(ctx, roastLLMTimeout)
	defer cancel()
	payload, _ := json.Marshal(roastPromptFacts(r))
	completion, err := roastCompletion(ctx, roastSystemPrompt(r), string(payload))
	if err != nil {
		slog.Warn("roast llm call failed", "error", err)
		return services.RoastFallbackText(r)
	}
	text := cleanRoastText(completion)
	if text == "" {
		return services.RoastFallbackText(r)
	}
	return text
}

const roastPromptRules = `Use ONLY the facts in the JSON the user sends. Never invent numbers, outages, technologies, causes or fixes that are not in it, and quote values exactly as given.
Write plain text: 3 to 5 sentences, under 90 words, no lists, no markdown, no emojis, no title, no preamble, no sign-off.
Pick the 3 or 4 weakest points, with their values. If there is a genuine strength, mention one.
Never insult people, never use profanity. Mock the setup, not the team.`

func roastSystemPrompt(r *services.Roast) string {
	subject := "You write Uptime Roast: a short roast of a website's production setup, read by developers, from a one-time check of the site."
	if r.Kind == services.RoastKindWeek {
		subject = "You write Uptime Roast: a short roast of how a website behaved in production over the 7 days we checked it every 5 minutes, read by developers."
	}
	tone := "Tone: savage but fair, dry and witty, like a comedian who knows ops."
	if r.Polite {
		tone = "Tone: friendly and constructive, like a senior SRE reviewing a colleague's setup. No jokes at their expense."
	}
	return subject + "\n" + tone + "\n" + roastPromptRules
}

// roastPromptFacts names every value with its unit, so the model has nothing to guess.
func roastPromptFacts(r *services.Roast) map[string]any {
	facts := map[string]any{"site": hostOfURL(r.URL), "score": r.Score, "score_out_of": 100}
	if w := r.Week; w != nil {
		facts["checks_run"] = w.Samples
		facts["failed_checks"] = w.Failures
		facts["uptime_percent"] = w.UptimePct
		facts["outages"] = w.Incidents
		if w.Incidents > 0 {
			facts["longest_outage_minutes"] = w.LongestIncidentMin
		}
		if w.Samples > w.Failures {
			facts["average_response_ms"] = w.AvgMs
			facts["p95_response_ms"] = w.P95Ms
			facts["slowest_response_ms"] = w.MaxMs
		}
		return facts
	}
	f := r.Facts
	if f == nil {
		return facts
	}
	facts["answered"] = f.Up && f.StatusCode < 400
	if f.StatusCode != 0 {
		facts["http_status"] = f.StatusCode
	}
	if f.Failure != "" {
		facts["failure"] = services.RoastFailureText(f.Failure)
	}
	facts["served_over_https"] = f.TLS != nil
	if f.Up {
		facts["response_time_ms"] = f.ResponseMs
		facts["protocol"] = f.Protocol
		facts["gzip_compression"] = f.Compressed
		facts["missing_security_headers"] = missingSecurityHeaders(f.Headers)
		facts["status_page"] = f.StatusPage != ""
	}
	if f.TLS != nil {
		facts["tls_certificate_days_left"] = f.TLS.DaysLeft
		facts["tls_issuer"] = f.TLS.Issuer
	}
	facts["http_redirects_to_https"] = f.HTTPSRedirect
	facts["ipv6"] = f.IPv6
	if f.ServerVersion != "" {
		facts["server_header_reveals"] = f.ServerVersion
	}
	return facts
}

func missingSecurityHeaders(h services.RoastHeaders) []string {
	missing := []string{}
	for _, header := range []struct {
		name    string
		present bool
	}{
		{"Strict-Transport-Security", h.HSTS},
		{"Content-Security-Policy", h.CSP},
		{"X-Frame-Options or frame-ancestors", h.FrameProtection},
		{"X-Content-Type-Options", h.NoSniff},
		{"Referrer-Policy", h.ReferrerPolicy},
	} {
		if !header.present {
			missing = append(missing, header.name)
		}
	}
	return missing
}

var (
	thinkBlock      = regexp.MustCompile(`(?s)<think>.*?</think>`)
	roastWhitespace = regexp.MustCompile(`\s+`)
)

// cleanRoastText strips reasoning blocks, markdown marks and wrapping quotes, and caps the length.
func cleanRoastText(s string) string {
	s = thinkBlock.ReplaceAllString(s, "")
	s = strings.NewReplacer("**", "", "__", "", "`", "").Replace(s)
	s = strings.TrimSpace(roastWhitespace.ReplaceAllString(s, " "))
	s = strings.Trim(s, `"“”`)
	if len(s) > roastMaxChars {
		cut := strings.LastIndex(s[:roastMaxChars], ". ")
		if cut <= 0 {
			return ""
		}
		s = s[:cut+1]
	}
	return strings.TrimSpace(s)
}
