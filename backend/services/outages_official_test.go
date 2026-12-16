package services

import "testing"

// Each reader must follow the component we measure, not the page as a whole,
// and must never turn a value it does not know into operational.
func TestOfficial_EachFormatReadsTheMeasuredComponent(t *testing.T) {
	cases := []struct {
		name   string
		target OutageTarget
		body   string
		want   string
	}{
		// SendGrid: "API v3" exists in the US and EU groups of the Twilio page.
		{"statuspage group US", OutageTarget{Group: "MAIL SENDING US", Component: "API v3"}, twilioJSON, OfficialOperational},
		{"statuspage group EU", OutageTarget{Group: "MAIL SENDING EU", Component: "API v3"}, twilioJSON, OfficialIncident},
		{"statuspage no group is ambiguous", OutageTarget{Component: "API v3"}, twilioJSON, OfficialUnknown},

		{"statusio component up", OutageTarget{Format: "statusio", Component: "API"}, statusioJSON, OfficialOperational},
		{"statusio component degraded", OutageTarget{Format: "statusio", Component: "CI/CD"}, statusioJSON, OfficialIncident},
		{"statusio overall", OutageTarget{Format: "statusio"}, statusioJSON, OfficialIncident},
		{"statusio unknown code", OutageTarget{Format: "statusio", Component: "Pages"}, statusioJSON, OfficialUnknown},

		{"slack incident here", OutageTarget{Format: "slack", Component: "Messaging"}, slackJSON, OfficialIncident},
		// The incident is on other services: ours may be fine, or renamed and down.
		{"slack incident elsewhere is unknown", OutageTarget{Format: "slack", Component: "Apps/Integrations/APIs"}, slackJSON, OfficialUnknown},
		{"slack global", OutageTarget{Format: "slack"}, slackJSON, OfficialIncident},
		{"slack all clear", OutageTarget{Format: "slack", Component: "Messaging"}, `{"status":"ok","active_incidents":[]}`, OfficialOperational},

		{"heroku system up", OutageTarget{Format: "heroku", Component: "Tools"}, herokuJSON, OfficialOperational},
		{"heroku system down", OutageTarget{Format: "heroku", Component: "Data"}, herokuJSON, OfficialIncident},
		{"heroku all systems", OutageTarget{Format: "heroku"}, herokuJSON, OfficialIncident},
		{"heroku missing system", OutageTarget{Format: "heroku", Component: "Platform"}, herokuJSON, OfficialUnknown},

		{"betterstack resource up", OutageTarget{Format: "betterstack", Component: "Huggingface Hub"}, betterstackJSON, OfficialOperational},
		{"betterstack resource down", OutageTarget{Format: "betterstack", Component: "Spaces Proxy"}, betterstackJSON, OfficialIncident},
		{"betterstack aggregate", OutageTarget{Format: "betterstack"}, betterstackJSON, OfficialIncident},
		{"betterstack unknown status", OutageTarget{Format: "betterstack", Component: "Jobs"}, betterstackJSON, OfficialUnknown},
	}
	for _, tc := range cases {
		if got := ReadOfficialStatus(tc.target, []byte(tc.body)); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestOfficial_EveryFormatTreatsGarbageAsUnknown(t *testing.T) {
	for format := range officialReaders {
		if got := ReadOfficialStatus(OutageTarget{Format: format, Component: "API"}, []byte("<html>")); got != OfficialUnknown {
			t.Errorf("format %q: got %q, want unknown", format, got)
		}
	}
}

const twilioJSON = `{"status":{"indicator":"minor"},"components":[
  {"id":"g1","name":"MAIL SENDING US","status":"operational","group":true},
  {"id":"g2","name":"MAIL SENDING EU","status":"major_outage","group":true},
  {"id":"c1","name":"API v3","status":"operational","group":false,"group_id":"g1"},
  {"id":"c2","name":"API v3","status":"major_outage","group":false,"group_id":"g2"}]}`

const statusioJSON = `{"result":{"status_overall":{"status_code":300},"status":[
  {"name":"API","status_code":100},{"name":"CI/CD","status_code":300},{"name":"Pages","status_code":999}]}}`

const slackJSON = `{"status":"active","active_incidents":[{"title":"Messages failing to send","services":["Messaging","Huddles"]}]}`

const herokuJSON = `{"status":[{"system":"Apps","status":"green"},{"system":"Data","status":"red"},{"system":"Tools","status":"green"}]}`

const betterstackJSON = `{"data":{"attributes":{"aggregate_state":"downtime"}},"included":[
  {"type":"status_page_resource","attributes":{"public_name":"Huggingface Hub","status":"operational"}},
  {"type":"status_page_resource","attributes":{"public_name":"Spaces Proxy","status":"downtime"}},
  {"type":"status_page_resource","attributes":{"public_name":"Jobs","status":"paused"}},
  {"type":"status_page_section","attributes":{"public_name":"Huggingface Hub","status":"downtime"}}]}`

// A misdeclared target must fail the load rather than read unknown, or the wrong region, forever.
func TestOutageTargets_InconsistentOfficialFieldsAreRejected(t *testing.T) {
	for name, entry := range map[string]string{
		"component without page":  `{slug: a, name: A, url: "https://a", component: API}`,
		"format without page":     `{slug: a, name: A, url: "https://a", format: heroku}`,
		"group on another format": `{slug: a, name: A, url: "https://a", statuspage: "https://s", format: betterstack, group: EU, component: API}`,
	} {
		if _, err := parseOutageTargets([]byte("targets:\n  - " + entry + "\n")); err == nil {
			t.Errorf("%s: must be rejected", name)
		}
	}
}
