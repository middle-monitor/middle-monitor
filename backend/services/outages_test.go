package services

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"middle-monitor/backend/models"
)

// The tracker publishes claims about other companies' services. Every rule
// below exists to keep a fault of ours from being published as theirs.

var outageNow = time.Date(2026, 12, 2, 14, 0, 0, 0, time.UTC)

// run builds samples one minute apart, newest first; true = failed.
func run(failed ...bool) []OutageSample {
	samples := make([]OutageSample, len(failed))
	for i, f := range failed {
		samples[i] = OutageSample{At: outageNow.Add(-time.Duration(i) * time.Minute), Failed: f}
	}
	return samples
}

func target(previous string, samples []OutageSample) OutageTargetSamples {
	return OutageTargetSamples{IntervalSeconds: 60, Previous: previous, Samples: samples}
}

func healthyControls() []OutageTargetSamples {
	c := target(MeasuredUp, run(false, false, false))
	c.Control = true
	return []OutageTargetSamples{c, c, c}
}

func stateOf(t *testing.T, tracked OutageTargetSamples) string {
	t.Helper()
	states := MeasuredStates(append(healthyControls(), tracked), outageNow).States
	return states[len(states)-1]
}

func TestOutage_ThreeFailuresInARowAreAnOutage(t *testing.T) {
	if got := stateOf(t, target(MeasuredUp, run(true, true, true))); got != MeasuredOutage {
		t.Errorf("3 consecutive failures must open an outage, got %q", got)
	}
}

// A single failed sample is a blip: publishing it would name a company for
// one dropped request.
func TestOutage_ABlipKeepsThePreviousState(t *testing.T) {
	if got := stateOf(t, target(MeasuredUp, run(true, true, false))); got != MeasuredUp {
		t.Errorf("2 failures then a success must not open an outage, got %q", got)
	}
	if got := stateOf(t, target(MeasuredOutage, run(false, true, true))); got != MeasuredOutage {
		t.Errorf("one success must not end an outage, got %q", got)
	}
}

func TestOutage_ThreeSuccessesEndAnOutage(t *testing.T) {
	if got := stateOf(t, target(MeasuredOutage, run(false, false, false))); got != MeasuredUp {
		t.Errorf("3 consecutive successes must end the outage, got %q", got)
	}
}

// A stopped prober must not keep the last verdict on the page.
func TestOutage_StaleResultsAreUnknown(t *testing.T) {
	stale := run(true, true, true)
	for i := range stale {
		stale[i].At = stale[i].At.Add(-10 * time.Minute)
	}
	if got := stateOf(t, target(MeasuredOutage, stale)); got != MeasuredUnknown {
		t.Errorf("results 10 intervals old must read unknown, got %q", got)
	}
}

// A failure our own resolver caused says nothing about the target.
func TestOutage_FailureOnOurSideIsUnknown(t *testing.T) {
	samples := run(true, true, true)
	samples[1].Ours = true
	if got := stateOf(t, target(MeasuredUp, samples)); got != MeasuredUnknown {
		t.Errorf("a failure caused on our side must read unknown, got %q", got)
	}
}

// When Google and Cloudflare DNS fail together, our network is down, not
// GitHub: nothing may read as an outage.
func TestOutage_FailingControlsMakeEverythingUnknown(t *testing.T) {
	controls := healthyControls()
	controls[0].Samples = run(true, true, true)
	controls[1].Samples = run(true, true, true)
	verdict := MeasuredStates(append(controls, target(MeasuredUp, run(true, true, true))), outageNow)
	for i, s := range verdict.States {
		if s != MeasuredUnknown {
			t.Errorf("target %d: with 2 controls down every state must be unknown, got %q", i, s)
		}
	}
	if !verdict.ControlsDown {
		t.Error("the verdict must say we were blind, so an open burst is not closed on it")
	}
}

func TestOutage_OneFailingControlIsNotEnough(t *testing.T) {
	controls := healthyControls()
	controls[0].Samples = run(true, true, true)
	states := MeasuredStates(append(controls, target(MeasuredUp, run(true, true, true))), outageNow).States
	if got := states[len(states)-1]; got != MeasuredOutage {
		t.Errorf("one control down must not mask a real outage, got %q", got)
	}
}

// Many services failing in the same minute may be us or a shared provider:
// one site cannot tell, so nothing is published, but the burst is kept with
// exactly the services it caught, for a second site to confirm.
func TestOutage_SimultaneousFailuresAreHeldAsABurst(t *testing.T) {
	targets := healthyControls()
	for i := 0; i < 20; i++ {
		failing := i < 6 // 30% of 20
		targets = append(targets, target(MeasuredUp, run(failing, failing, failing)))
	}
	verdict := MeasuredStates(targets, outageNow)
	for i, s := range verdict.States {
		if s != MeasuredUnknown {
			t.Errorf("target %d: 30%% failing at once must read unknown, got %q", i, s)
		}
	}
	want := []int{3, 4, 5, 6, 7, 8}
	if len(verdict.Burst) != len(want) {
		t.Fatalf("the burst must hold the 6 failing targets, got %v", verdict.Burst)
	}
	for i := range want {
		if verdict.Burst[i] != want[i] {
			t.Errorf("burst = %v, want %v", verdict.Burst, want)
			break
		}
	}
}

// With the controls down we saw nothing: a burst then would record our own
// outage as a provider's.
func TestOutage_NoBurstWhileControlsAreDown(t *testing.T) {
	targets := healthyControls()
	targets[0].Samples = run(true, true, true)
	targets[1].Samples = run(true, true, true)
	for i := 0; i < 10; i++ {
		targets = append(targets, target(MeasuredUp, run(true, true, true)))
	}
	if verdict := MeasuredStates(targets, outageNow); verdict.Burst != nil {
		t.Errorf("controls down must not record a burst, got %v", verdict.Burst)
	}
}

// Failures our resolver caused are ours, not a provider's: they do not count
// toward a burst.
func TestOutage_OurFailuresDoNotMakeABurst(t *testing.T) {
	targets := healthyControls()
	for i := 0; i < 10; i++ {
		samples := run(true, true, true)
		samples[0].Ours = true
		targets = append(targets, target(MeasuredUp, samples))
	}
	if verdict := MeasuredStates(targets, outageNow); verdict.Burst != nil {
		t.Errorf("failures on our side must not form a burst, got %v", verdict.Burst)
	}
}

// With few targets, 30% is one or two services: a real two-service outage
// must still show. The floor of 5 keeps it visible.
func TestOutage_FewSimultaneousFailuresStayReal(t *testing.T) {
	targets := healthyControls()
	for i := 0; i < 10; i++ {
		failing := i < 4
		targets = append(targets, target(MeasuredUp, run(failing, failing, failing)))
	}
	states := MeasuredStates(targets, outageNow).States
	if states[3] != MeasuredOutage {
		t.Errorf("4 of 10 failing is under the floor of 5 and must stay an outage, got %q", states[3])
	}
}

func TestOutage_RunStartIsTheFirstSampleOfTheRun(t *testing.T) {
	samples := run(true, true, true, false)
	if got := OutageRunStart(samples); !got.Equal(outageNow.Add(-2 * time.Minute)) {
		t.Errorf("an outage starts at its first failed sample, got %v", got)
	}
}

const summaryJSON = `{
  "status": {"indicator": "major"},
  "components": [
    {"name": "API Requests", "status": "operational", "group": false},
    {"name": "Actions", "status": "major_outage", "group": false},
    {"name": "Webhooks", "status": "under_maintenance", "group": false},
    {"name": "Dup", "status": "operational", "group": false},
    {"name": "Dup", "status": "major_outage", "group": false},
    {"name": "Grouped", "status": "major_outage", "group": true},
    {"name": "Grouped", "status": "operational", "group": false}
  ]
}`

// The comparison is per component: GitHub Actions being down says nothing
// about the API we measure.
func TestOfficial_ReadsTheMeasuredComponentOnly(t *testing.T) {
	cases := []struct {
		component string
		want      string
	}{
		{"API Requests", OfficialOperational},
		{"Actions", OfficialIncident},
		{"Webhooks", OfficialIncident},
		{"Grouped", OfficialOperational},
		{"", OfficialIncident},
	}
	for _, tc := range cases {
		if got := ReadOfficialStatus(OutageTarget{Component: tc.component}, []byte(summaryJSON)); got != tc.want {
			t.Errorf("component %q: got %q, want %q", tc.component, got, tc.want)
		}
	}
}

// Defaulting to operational would turn every renamed component or broken page
// into an "unreported outage".
func TestOfficial_UnreadableIsUnknownNeverOperational(t *testing.T) {
	cases := map[string][]byte{
		"renamed component":   []byte(summaryJSON),
		"ambiguous component": []byte(summaryJSON),
		"not json":            []byte("<html>"),
	}
	components := map[string]string{"renamed component": "API", "ambiguous component": "Dup", "not json": "API Requests"}
	for name, body := range cases {
		if got := ReadOfficialStatus(OutageTarget{Component: components[name]}, body); got != OfficialUnknown {
			t.Errorf("%s: got %q, want unknown", name, got)
		}
	}
}

func TestOutageTargets_EmbeddedListIsValid(t *testing.T) {
	targets, err := LoadOutageTargets()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	controls := 0
	for _, tg := range targets {
		if tg.Control {
			controls++
		}
		// A component without a page would silently compare against nothing.
		if (tg.Component != "" || tg.Group != "" || tg.Format != "") && tg.StatusPage == "" {
			t.Errorf("%s names a component, group or format but no status page", tg.Slug)
		}
	}
	if controls < outageControlsDownMin+1 {
		t.Errorf("the controls rule needs at least %d controls, got %d", outageControlsDownMin+1, controls)
	}
}

// A typo in a format must fail the load, not read every page as unknown in silence.
func TestOutageTargets_UnknownFormatIsRejected(t *testing.T) {
	data := []byte("targets:\n  - {slug: a, name: A, url: \"https://a\", statuspage: \"https://s\", format: statsio}\n")
	if _, err := parseOutageTargets(data); err == nil {
		t.Error("an unknown format must be rejected")
	}
}

func TestOutageTargets_DuplicateSlugIsRejected(t *testing.T) {
	data := []byte("targets:\n  - {slug: a, name: A, url: \"https://a\"}\n  - {slug: a, name: B, url: \"https://b\"}\n")
	if _, err := parseOutageTargets(data); err == nil {
		t.Error("two targets with one slug would share one check, must be rejected")
	}
}

func TestOutage_TimeToAcknowledge(t *testing.T) {
	start := outageNow.Add(-60 * time.Minute)
	ack := outageNow.Add(-31 * time.Minute)
	end := outageNow.Add(-10 * time.Minute)
	before := start.Add(-5 * time.Minute)
	cases := []struct {
		name string
		e    OutageSnapshotEvent
		want int
	}{
		{"acknowledged after 29 min", OutageSnapshotEvent{StartedAt: start, EndedAt: &end, AcknowledgedAt: &ack}, 29},
		{"never acknowledged counts its whole length", OutageSnapshotEvent{StartedAt: start, EndedAt: &end}, 50},
		{"ongoing counts until now", OutageSnapshotEvent{StartedAt: start}, 60},
		{"declared before we saw it", OutageSnapshotEvent{StartedAt: start, AcknowledgedAt: &before}, 0},
	}
	for _, tc := range cases {
		if got := unacknowledgedMinutes(tc.e, outageNow); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}

// The tracker's org is created by slug on the worker's start: a customer who
// signed up with that slug first would be taken over. Signup must refuse it.
func TestSignup_OutagesSlugIsReserved(t *testing.T) {
	db, mock := newDB(t)
	mock.ExpectQuery("SELECT id FROM users WHERE email").WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery("SELECT id FROM organizations WHERE slug").WillReturnError(sql.ErrNoRows)

	_, _, err := NewAuthService(db).Register(models.RegisterRequest{
		Email: "owner@example.com", Password: "Passw0rdOK", Name: "Owner",
		OrganizationName: "Outages", OrganizationSlug: OutagesOrgSlug,
	})
	if !errors.Is(err, ErrOrgExists) {
		t.Fatalf("signing up with the reserved slug must fail as taken, got %v", err)
	}
}

// A lapsed or hijacked status page domain could redirect the worker to an
// internal service: the fetch goes through the same guard as the checks.
func TestOfficial_FetchRefusesPrivateTargets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"status":{"indicator":"none"},"components":[]}`))
	}))
	defer srv.Close()

	t.Setenv("BLOCK_PRIVATE_TARGETS", "false")
	if _, err := FetchOfficialStatus(srv.URL); err != nil {
		t.Fatalf("control: an unguarded fetch must work, got %v", err)
	}
	t.Setenv("BLOCK_PRIVATE_TARGETS", "true")
	if _, err := FetchOfficialStatus(srv.URL); err == nil {
		t.Error("with private targets blocked, a loopback status page must be refused")
	}
}
