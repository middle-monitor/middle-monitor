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

type statuspageSummary struct {
	Status struct {
		Indicator string `json:"indicator"`
	} `json:"status"`
	Components []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
		Group  bool   `json:"group"`
	} `json:"components"`
}

// FetchStatuspageSummary downloads the summary.json of an Atlassian Statuspage or compatible page.
func FetchStatuspageSummary(baseURL string) ([]byte, error) {
	url := baseURL + "/api/v2/summary.json"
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

// OfficialStatusFromSummary reads one component's status, or the global indicator when component is empty.
func OfficialStatusFromSummary(summary []byte, component string) string {
	// Anything unreadable is unknown, never operational: green by default would
	// manufacture unreported outages.
	var page statuspageSummary
	if err := json.Unmarshal(summary, &page); err != nil {
		return OfficialUnknown
	}
	if component == "" {
		switch page.Status.Indicator {
		case "none":
			return OfficialOperational
		case "minor", "major", "critical", "maintenance":
			return OfficialIncident
		}
		return OfficialUnknown
	}
	status, matches := "", 0
	for _, c := range page.Components {
		if !c.Group && c.Name == component {
			status = c.Status
			matches++
		}
	}
	if matches != 1 {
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
