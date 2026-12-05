package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"middle-monitor/backend/services"
)

func stubRoastLLM(t *testing.T, reply string, err error) *string {
	t.Helper()
	t.Setenv("OPENAI_API_KEY", "sk-test")
	t.Setenv("ANTHROPIC_API_KEY", "")
	var sentUser string
	orig := roastCompletion
	roastCompletion = func(_ context.Context, _, user string) (string, error) {
		sentUser = user
		return reply, err
	}
	t.Cleanup(func() { roastCompletion = orig })
	return &sentUser
}

func slowSite() *services.Roast {
	return &services.Roast{
		Kind: services.RoastKindInstant, URL: "https://example.com/", Score: 41,
		Facts: &services.RoastFacts{Up: true, StatusCode: 200, ResponseMs: 1400, TLS: &services.SiteCheckTLS{Issuer: "R3", DaysLeft: 9}},
	}
}

// The roast is the page: an LLM outage must still hand the visitor a roast
// built from the measurements, never an error or an empty card.
func TestWriteRoastTextFallsBackWhenTheLLMFails(t *testing.T) {
	stubRoastLLM(t, "", errors.New("provider down"))
	text := writeRoastText(context.Background(), slowSite())
	if !strings.Contains(text, "1400 ms") {
		t.Fatalf("fallback lost the measured values: %q", text)
	}
}

// The model can only be faithful to what it is told: every measured value it
// may quote is in the payload, with its unit in the name.
func TestRoastPromptCarriesTheExactMeasurements(t *testing.T) {
	sent := stubRoastLLM(t, "Your site takes 1400 ms. Bold.", nil)
	text := writeRoastText(context.Background(), slowSite())
	if text != "Your site takes 1400 ms. Bold." {
		t.Fatalf("model text not used: %q", text)
	}
	for _, want := range []string{`"response_time_ms":1400`, `"tls_certificate_days_left":9`, `"score":41`, `"site":"example.com"`} {
		if !strings.Contains(*sent, want) {
			t.Errorf("prompt misses %s: %s", want, *sent)
		}
	}
}

// Reasoning models emit their thinking first; it must never reach the card.
func TestCleanRoastTextDropsReasoningAndMarkdown(t *testing.T) {
	got := cleanRoastText("<think>score is low, be mean</think>\n\n\"**Ouch.** Your site is slow.\"")
	if got != "Ouch. Your site is slow." {
		t.Fatalf("got %q", got)
	}
}

// A runaway answer is cut at a sentence end, or dropped for the fallback.
func TestCleanRoastTextCapsLength(t *testing.T) {
	long := strings.Repeat("This is a sentence. ", 60)
	got := cleanRoastText(long)
	if len(got) > roastMaxChars || !strings.HasSuffix(got, ".") {
		t.Fatalf("not cut at a sentence: %d chars, %q", len(got), got[len(got)-20:])
	}
	if cleanRoastText(strings.Repeat("a", roastMaxChars+50)) != "" {
		t.Fatal("an unbroken wall of text must be dropped")
	}
}

// Polite mode is a promise to people sharing the result at work.
func TestRoastSystemPromptFollowsTone(t *testing.T) {
	r := slowSite()
	if strings.Contains(roastSystemPrompt(r), "friendly") {
		t.Fatal("spicy roast got the polite tone")
	}
	r.Polite = true
	if !strings.Contains(roastSystemPrompt(r), "friendly") {
		t.Fatal("polite roast got the spicy tone")
	}
}
