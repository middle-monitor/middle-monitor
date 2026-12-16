package services

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"middle-monitor/backend/internal/netguard"
)

// Official status of a tracked service, read from its status page. Maintenance
// counts as an incident: the service told its users something was going on.
const (
	OfficialOperational = "operational"
	OfficialIncident    = "incident"
	OfficialUnknown     = "unknown"
)

const officialStatusMaxBody = 4 << 20

const officialStatusTimeout = 10 * time.Second

// officialReaders maps a format (empty = Atlassian Statuspage) to its URL path and parser.
var officialReaders = map[string]struct {
	path string
	read func(body []byte, t OutageTarget) string
}{
	"":            {"/api/v2/summary.json", readStatuspage},
	"statusio":    {"", readStatusio},
	"slack":       {"/api/v2.0.0/current", readSlack},
	"heroku":      {"/api/v4/current-status", readHeroku},
	"betterstack": {"/index.json", readBetterstack},
}

// OfficialStatusURL is the machine-readable endpoint of a target's status page.
func OfficialStatusURL(t OutageTarget) string {
	return t.StatusPage + officialReaders[t.Format].path
}

// ReadOfficialStatus turns a status page answer into the target's official status.
func ReadOfficialStatus(t OutageTarget, body []byte) string {
	reader, ok := officialReaders[t.Format]
	if !ok {
		return OfficialUnknown
	}
	return reader.read(body, t)
}

// officialFrom maps a page's own vocabulary; a value it does not know is unknown, never operational.
func officialFrom(value, operational string, incidents ...string) string {
	if value == operational {
		return OfficialOperational
	}
	for _, v := range incidents {
		if value == v {
			return OfficialIncident
		}
	}
	return OfficialUnknown
}

type statuspageSummary struct {
	Status struct {
		Indicator string `json:"indicator"`
	} `json:"status"`
	Components []struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Status  string `json:"status"`
		Group   bool   `json:"group"`
		GroupID string `json:"group_id"`
	} `json:"components"`
	Incidents             []statuspageIncident `json:"incidents"`
	ScheduledMaintenances []statuspageIncident `json:"scheduled_maintenances"`
}

type statuspageIncident struct {
	Name       string          `json:"name"`
	Status     string          `json:"status"`
	Components []statuspageRef `json:"components"`
}

type statuspageRef struct {
	ID string `json:"id"`
}

// FetchOfficialStatus downloads the machine-readable answer of a status page.
func FetchOfficialStatus(url string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOfficialStatusFetch, err)
	}
	req.Header.Set("User-Agent", "MiddleMonitorOutages/1.0 (+https://middlemonitor.io/outages)")
	// Status pages are third-party domains that can lapse or be taken over: a
	// redirect must not walk the worker into the internal network.
	resp, err := netguard.HTTPClient(officialStatusTimeout).Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOfficialStatusFetch, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &OfficialStatusHTTPError{URL: url, StatusCode: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, officialStatusMaxBody))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOfficialStatusFetch, err)
	}
	return body, nil
}

// readStatuspage reads one component's status, or the global indicator when component is empty.
func readStatuspage(summary []byte, t OutageTarget) string {
	// Anything unreadable is unknown, never operational: green by default would
	// manufacture unreported outages.
	var page statuspageSummary
	if err := json.Unmarshal(summary, &page); err != nil {
		return OfficialUnknown
	}
	component := t.Component
	if component == "" {
		switch page.Status.Indicator {
		case "none":
			return OfficialOperational
		case "minor", "major", "critical", "maintenance":
			return OfficialIncident
		}
		return OfficialUnknown
	}
	_, status, ok := statuspageComponent(page, t)
	if !ok {
		return OfficialUnknown
	}
	switch status {
	case "operational":
		return OfficialOperational
	case "degraded_performance", "partial_outage", "major_outage", "under_maintenance":
		return OfficialIncident
	}
	return OfficialUnknown
}

// statuspageComponent finds the measured component by name and group; ok is false unless exactly one matches.
func statuspageComponent(page statuspageSummary, t OutageTarget) (id, status string, ok bool) {
	groups := map[string]string{}
	for _, c := range page.Components {
		if c.Group {
			groups[c.ID] = c.Name
		}
	}
	matches := 0
	for _, c := range page.Components {
		if !c.Group && c.Name == t.Component && (t.Group == "" || groups[c.GroupID] == t.Group) {
			id, status = c.ID, c.Status
			matches++
		}
	}
	return id, status, matches == 1
}

// readStatusio reads status.io codes: 100 operational, 200 maintenance, 300-600 degraded to security event.
func readStatusio(body []byte, t OutageTarget) string {
	var page struct {
		Result struct {
			Overall struct {
				Code int `json:"status_code"`
			} `json:"status_overall"`
			Status []struct {
				Name string `json:"name"`
				Code int    `json:"status_code"`
			} `json:"status"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return OfficialUnknown
	}
	code, matches := page.Result.Overall.Code, 1
	if t.Component != "" {
		matches = 0
		for _, c := range page.Result.Status {
			if c.Name == t.Component {
				code = c.Code
				matches++
			}
		}
	}
	if matches != 1 {
		return OfficialUnknown
	}
	return officialFrom(fmt.Sprint(code), "100", "200", "300", "400", "500", "600")
}

// readSlack reads slack-status.com, which names services only inside active incidents.
func readSlack(body []byte, t OutageTarget) string {
	var page struct {
		Status    string `json:"status"`
		Incidents []struct {
			Services []string `json:"services"`
		} `json:"active_incidents"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return OfficialUnknown
	}
	status := officialFrom(page.Status, "ok", "active", "broken")
	if status != OfficialIncident || t.Component == "" {
		return status
	}
	for _, incident := range page.Incidents {
		for _, s := range incident.Services {
			if s == t.Component {
				return OfficialIncident
			}
		}
	}
	// Another service's incident and a renamed component look the same here.
	return OfficialUnknown
}

// readHeroku reads one system of status.heroku.com, or all of them when component is empty.
func readHeroku(body []byte, t OutageTarget) string {
	var page struct {
		Status []struct {
			System string `json:"system"`
			Status string `json:"status"`
		} `json:"status"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return OfficialUnknown
	}
	result, matches := OfficialOperational, 0
	for _, s := range page.Status {
		if t.Component != "" && s.System != t.Component {
			continue
		}
		matches++
		switch officialFrom(s.Status, "green", "yellow", "red") {
		case OfficialUnknown:
			return OfficialUnknown
		case OfficialIncident:
			result = OfficialIncident
		}
	}
	if matches == 0 || (t.Component != "" && matches != 1) {
		return OfficialUnknown
	}
	return result
}

// readBetterstack reads one resource of a Better Stack status page, or its aggregate state.
func readBetterstack(body []byte, t OutageTarget) string {
	var page struct {
		Data struct {
			Attributes struct {
				State string `json:"aggregate_state"`
			} `json:"attributes"`
		} `json:"data"`
		Included []struct {
			Type       string `json:"type"`
			Attributes struct {
				Name   string `json:"public_name"`
				Status string `json:"status"`
			} `json:"attributes"`
		} `json:"included"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return OfficialUnknown
	}
	state, matches := page.Data.Attributes.State, 1
	if t.Component != "" {
		matches = 0
		for _, r := range page.Included {
			if r.Type == "status_page_resource" && r.Attributes.Name == t.Component {
				state = r.Attributes.Status
				matches++
			}
		}
	}
	if matches != 1 {
		return OfficialUnknown
	}
	return officialFrom(state, "operational", "degraded", "downtime", "maintenance")
}
