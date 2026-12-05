package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"sort"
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
"lost_points" lists the only weaknesses, already judged against our grid: roast those, biggest losses first. "full_marks" are strengths: never mock, doubt or downplay them; you may name one as a strength. "other_weaknesses", when present, may be roasted too. If "lost_points" is empty, admit there is nothing to roast.
Write plain text: 3 to 5 sentences, under 90 words, no lists, no markdown, no emojis, no title, no preamble, no sign-off.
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

type roastLostPoint struct {
	Check      string `json:"check"`
	Measured   string `json:"measured"`
	PointsLost int    `json:"points_lost"`
}

// roastPromptFacts hands the model each grid line already judged: a model left
// to judge raw values mocked a 181 ms response as slow.
func roastPromptFacts(r *services.Roast) map[string]any {
	lost := []roastLostPoint{}
	full := []string{}
	for _, p := range r.Parts {
		measured := roastMeasured(p.Key, r)
		if measured == "" {
			continue
		}
		label := roastCheckLabels[p.Key]
		if p.Points == p.Max {
			full = append(full, label+": "+measured)
			continue
		}
		lost = append(lost, roastLostPoint{Check: label, Measured: measured, PointsLost: p.Max - p.Points})
	}
	sort.SliceStable(lost, func(i, j int) bool { return lost[i].PointsLost > lost[j].PointsLost })
	facts := map[string]any{"site": hostOfURL(r.URL), "score": r.Score, "score_out_of": 100, "lost_points": lost, "full_marks": full}
	if r.Facts != nil && r.Facts.ServerVersion != "" {
		facts["other_weaknesses"] = []string{"Server header reveals " + r.Facts.ServerVersion}
	}
	return facts
}

var roastCheckLabels = map[string]string{
	"up":               "site answers",
	"response_time":    "response time",
	"tls":              "TLS certificate",
	"security_headers": "security headers",
	"status_page":      "status page",
	"https_redirect":   "http to https redirect",
	"ipv6":             "IPv6",
	"http2":            "HTTP/2",
	"compression":      "compression",
	"uptime":           "uptime",
	"p95_latency":      "p95 response time",
	"incidents":        "outages",
}

// roastMeasured is the value behind one grid line, or "" when the site gave nothing to measure.
func roastMeasured(key string, r *services.Roast) string {
	if w := r.Week; w != nil {
		switch key {
		case "uptime":
			return fmt.Sprintf("%.2f%% over %d checks", w.UptimePct, w.Samples)
		case "p95_latency":
			if w.Samples == w.Failures {
				return ""
			}
			return fmt.Sprintf("%d ms (average %d ms, worst %d ms)", w.P95Ms, w.AvgMs, w.MaxMs)
		case "incidents":
			if w.Incidents == 0 {
				return "no outage"
			}
			return fmt.Sprintf("%d outages, the longest about %d minutes", w.Incidents, w.LongestIncidentMin)
		}
		return ""
	}
	f := r.Facts
	if f == nil {
		return ""
	}
	if key == "up" {
		if f.Failure != "" {
			return services.RoastFailureText(f.Failure)
		}
		return fmt.Sprintf("HTTP %d", f.StatusCode)
	}
	if key == "ipv6" {
		return yesNo(f.IPv6, "has an IPv6 address", "no IPv6 address")
	}
	if !f.Up {
		return ""
	}
	switch key {
	case "response_time":
		return fmt.Sprintf("%d ms", f.ResponseMs)
	case "tls":
		if f.TLS == nil {
			return "no TLS, plain http"
		}
		return fmt.Sprintf("valid, %d days left", f.TLS.DaysLeft)
	case "security_headers":
		if missing := missingSecurityHeaders(f.Headers); len(missing) > 0 {
			return "missing " + strings.Join(missing, ", ")
		}
		return "all present"
	case "status_page":
		return yesNo(f.StatusPage != "", "found", "none found")
	case "https_redirect":
		return yesNo(f.HTTPSRedirect, "redirects", "plain http does not redirect to https")
	case "http2":
		return f.Protocol
	case "compression":
		return yesNo(f.Compressed, "gzip", "none")
	}
	return ""
}

func yesNo(ok bool, yes, no string) string {
	if ok {
		return yes
	}
	return no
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
