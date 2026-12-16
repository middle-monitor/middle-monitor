package services

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// A title sits next to our measurement: naming another component's incident
// would explain our outage with someone else's words.
func TestOfficialTitle_NamesOnlyTheIncidentsOfTheMeasuredComponent(t *testing.T) {
	api := OutageTarget{Component: "API"}
	cases := []struct {
		name   string
		target OutageTarget
		body   string
		want   string
	}{
		{"tagged incident on our component", api, statuspageTitlesJSON(`
			{"name":"Webhooks delayed","status":"investigating","components":[{"id":"hooks"}]},
			{"name":"Elevated API errors","status":"identified","components":[{"id":"api"},{"id":"hooks"}]}`, ""), "Elevated API errors"},
		{"incident on another component only", api, statuspageTitlesJSON(`
			{"name":"Webhooks delayed","status":"investigating","components":[{"id":"hooks"}]}`, ""), ""},
		// Supabase never tags incidents: the untagged one is the only lead.
		{"untagged incident when none names ours", api, statuspageTitlesJSON(`
			{"name":"Logs and Metrics Issues","status":"investigating"}`, ""), "Logs and Metrics Issues"},
		{"tagged incident wins over untagged", api, statuspageTitlesJSON(`
			{"name":"Logs and Metrics Issues","status":"investigating"},
			{"name":"Elevated API errors","status":"identified","components":[{"id":"api"}]}`, ""), "Elevated API errors"},
		{"maintenance in progress counts", api, statuspageTitlesJSON("", `
			{"name":"Database upgrade","status":"in_progress","components":[{"id":"api"}]},
			{"name":"Next week upgrade","status":"scheduled","components":[{"id":"api"}]}`), "Database upgrade"},
		{"whole page names every incident", OutageTarget{}, statuspageTitlesJSON(`
			{"name":"Webhooks delayed","status":"investigating","components":[{"id":"hooks"}]},
			{"name":"Elevated API errors","status":"identified","components":[{"id":"api"}]}`, ""), "Webhooks delayed; Elevated API errors"},
		{"component not on the page", OutageTarget{Component: "Pages"}, statuspageTitlesJSON(`
			{"name":"Logs and Metrics Issues","status":"investigating"}`, ""), ""},

		{"slack incident on our service", OutageTarget{Format: "slack", Component: "Messaging"}, slackJSON, "Messages failing to send"},
		{"slack incident elsewhere", OutageTarget{Format: "slack", Component: "Apps/Integrations/APIs"}, slackJSON, ""},
		{"format without titles", OutageTarget{Format: "heroku", Component: "Data"}, herokuJSON, ""},
		{"garbage", api, "<html>", ""},
	}
	for _, tc := range cases {
		if got := ReadOfficialTitle(tc.target, []byte(tc.body)); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestOfficialTitle_IsBounded(t *testing.T) {
	long := strings.Repeat("é", officialTitleMaxRunes+50)
	got := ReadOfficialTitle(OutageTarget{}, []byte(statuspageTitlesJSON(`{"name":"`+long+`","status":"investigating"}`, "")))
	if utf8.RuneCountInString(got) != officialTitleMaxRunes || !utf8.ValidString(got) {
		t.Errorf("a third-party title is cut to %d whole runes, got %d", officialTitleMaxRunes, utf8.RuneCountInString(got))
	}
}

func statuspageTitlesJSON(incidents, maintenances string) string {
	return `{"status":{"indicator":"minor"},"components":[
	  {"id":"api","name":"API","status":"partial_outage"},
	  {"id":"hooks","name":"Webhooks","status":"degraded_performance"}],
	  "incidents":[` + incidents + `],"scheduled_maintenances":[` + maintenances + `]}`
}
