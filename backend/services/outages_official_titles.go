package services

import (
	"encoding/json"
	"slices"
	"strings"
)

// Titles are third-party text shown on our pages: bounded, never trusted for length.
const officialTitleMaxRunes = 200

// officialTitleReaders names the active incidents, for the formats whose answer carries titles.
var officialTitleReaders = map[string]func(body []byte, t OutageTarget) []string{
	"":      statuspageTitles,
	"slack": slackTitles,
}

// ReadOfficialTitle names the incidents a status page shows for the target, empty when it names none.
func ReadOfficialTitle(t OutageTarget, body []byte) string {
	read, ok := officialTitleReaders[t.Format]
	if !ok {
		return ""
	}
	title := strings.Join(read(body, t), "; ")
	if runes := []rune(title); len(runes) > officialTitleMaxRunes {
		title = string(runes[:officialTitleMaxRunes])
	}
	return title
}

func statuspageTitles(summary []byte, t OutageTarget) []string {
	var page statuspageSummary
	if err := json.Unmarshal(summary, &page); err != nil {
		return nil
	}
	active := page.Incidents
	for _, m := range page.ScheduledMaintenances {
		if m.Status == "in_progress" || m.Status == "verifying" {
			active = append(active, m)
		}
	}
	var id string
	if t.Component != "" {
		var ok bool
		if id, _, ok = statuspageComponent(page, t); !ok {
			return nil
		}
	}
	var listed, unlisted []string
	for _, incident := range active {
		if incident.Name == "" {
			continue
		}
		switch {
		case t.Component == "":
			listed = append(listed, incident.Name)
		case len(incident.Components) == 0:
			unlisted = append(unlisted, incident.Name)
		case slices.Contains(incident.Components, statuspageRef{ID: id}):
			listed = append(listed, incident.Name)
		}
	}
	// Some pages never tag incidents with components: those titles stand only
	// when no incident names ours, and one naming other components never does.
	if len(listed) > 0 {
		return listed
	}
	return unlisted
}

func slackTitles(body []byte, t OutageTarget) []string {
	var page struct {
		Incidents []struct {
			Title    string   `json:"title"`
			Services []string `json:"services"`
		} `json:"active_incidents"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil
	}
	var titles []string
	for _, incident := range page.Incidents {
		if incident.Title != "" && (t.Component == "" || slices.Contains(incident.Services, t.Component)) {
			titles = append(titles, incident.Title)
		}
	}
	return titles
}
