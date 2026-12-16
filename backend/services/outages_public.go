package services

import (
	"database/sql"
	"time"
)

// Public timelines span a week: a short outage still shows on a phone-wide bar.
const publicOutagesDays = 7

// PublicOutages is what the public /outages page shows: both sides as recorded, no verdict.
type PublicOutages struct {
	GeneratedAt time.Time             `json:"generated_at"`
	Since       time.Time             `json:"since"`
	Gaps        []PublicOutageSpan    `json:"gaps"`
	Services    []PublicOutageService `json:"services"`
}

// PublicOutageSpan is a period the tracker itself was not running.
type PublicOutageSpan struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

type PublicOutageChange struct {
	At    time.Time `json:"at"`
	State string    `json:"state"`
	// Errors summarizes the failed checks of a measured outage inside the window.
	Errors []PublicOutageError `json:"errors,omitempty"`
	// Title is what the status page called an official incident.
	Title string `json:"title,omitempty"`
}

// PublicOutageService lists each side's changes; the first one may predate Since and sets the opening state.
type PublicOutageService struct {
	Slug            string               `json:"slug"`
	Name            string               `json:"name"`
	Category        string               `json:"category"`
	HasOfficialPage bool                 `json:"has_official_page"`
	Measured        []PublicOutageChange `json:"measured"`
	Official        []PublicOutageChange `json:"official"`
}

// GetPublicOutages returns the last week of every measured service, controls left out.
func GetPublicOutages(db *sql.DB, now time.Time) (*PublicOutages, error) {
	since := now.Add(-publicOutagesDays * 24 * time.Hour)
	out := &PublicOutages{GeneratedAt: now, Since: since, Gaps: []PublicOutageSpan{}, Services: []PublicOutageService{}}

	declared, err := LoadOutageTargets()
	if err != nil {
		return nil, err
	}
	hasPage := map[string]bool{}
	for _, t := range declared {
		hasPage[t.Slug] = t.StatusPage != ""
	}

	rows, err := db.Query(`SELECT id, slug, name, category FROM outage_targets WHERE NOT control ORDER BY category, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	index := map[int64]int{}
	for rows.Next() {
		var id int64
		s := PublicOutageService{Measured: []PublicOutageChange{}, Official: []PublicOutageChange{}}
		if err := rows.Scan(&id, &s.Slug, &s.Name, &s.Category); err != nil {
			return nil, err
		}
		s.HasOfficialPage = hasPage[s.Slug]
		index[id] = len(out.Services)
		out.Services = append(out.Services, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if err := publicOutageChanges(db, publicMeasuredChangesSQL, since, func(id int64, c PublicOutageChange) {
		if i, ok := index[id]; ok {
			out.Services[i].Measured = append(out.Services[i].Measured, c)
		}
	}); err != nil {
		return nil, err
	}
	if err := attachOutageErrors(db, out, index, since); err != nil {
		return nil, err
	}
	if err := publicOutageChanges(db, publicOfficialChangesSQL, since, func(id int64, c PublicOutageChange) {
		if i, ok := index[id]; ok {
			out.Services[i].Official = append(out.Services[i].Official, c)
		}
	}); err != nil {
		return nil, err
	}
	if out.Gaps, err = publicOutageGaps(db, since, now); err != nil {
		return nil, err
	}
	return out, nil
}

// Changes inside the window, plus the last one before it for the opening state.
const publicMeasuredChangesSQL = `
	SELECT target_id, state, changed_at, id, '' FROM (
		SELECT DISTINCT ON (target_id) target_id, state, changed_at, id FROM outage_measured_changes
		 WHERE changed_at <= $1 ORDER BY target_id, changed_at DESC, id DESC
	) opening
	UNION ALL
	SELECT target_id, state, changed_at, id, '' FROM outage_measured_changes WHERE changed_at > $1
	ORDER BY 1, 3, 4`

const publicOfficialChangesSQL = `
	SELECT target_id, status, changed_at, id, title FROM (
		SELECT DISTINCT ON (target_id) target_id, status, changed_at, id, title FROM outage_official_changes
		 WHERE changed_at <= $1 ORDER BY target_id, changed_at DESC, id DESC
	) opening
	UNION ALL
	SELECT target_id, status, changed_at, id, title FROM outage_official_changes WHERE changed_at > $1
	ORDER BY 1, 3, 4`

func publicOutageChanges(db *sql.DB, query string, since time.Time, add func(int64, PublicOutageChange)) error {
	rows, err := db.Query(query, since)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, changeID int64
		var c PublicOutageChange
		if err := rows.Scan(&id, &c.State, &c.At, &changeID, &c.Title); err != nil {
			return err
		}
		add(id, c)
	}
	return rows.Err()
}

// attachOutageErrors counts the failed checks behind each measured outage, by public reason.
func attachOutageErrors(db *sql.DB, out *PublicOutages, index map[int64]int, since time.Time) error {
	rows, err := db.Query(`
		SELECT t.id, r.timestamp, COALESCE(r.message, '') FROM service_results r
		  JOIN outage_targets t ON t.service_id = r.service_id
		 WHERE NOT t.control AND r.status = 'failure' AND r.timestamp > $1`, since)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var at time.Time
		var message string
		if err := rows.Scan(&id, &at, &message); err != nil {
			return err
		}
		i, ok := index[id]
		if !ok {
			continue
		}
		// Blips and failures outside an outage stay out: the page only explains outages.
		if c := outageChangeAt(out.Services[i].Measured, at); c != nil {
			c.addError(message)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	sortOutageErrors(out.Services)
	return nil
}

// publicOutageGaps lists past gaps and, when the tracker has stopped beating, the one still open.
func publicOutageGaps(db *sql.DB, since, now time.Time) ([]PublicOutageSpan, error) {
	rows, err := db.Query(`
		SELECT started_at, ended_at FROM outage_tracker_gaps WHERE ended_at > $1
		UNION ALL
		SELECT beat_at, $2::timestamptz FROM outage_tracker_heartbeat
		 WHERE beat_at < $2::timestamptz - make_interval(secs => $3)
		ORDER BY 1`, since, now, OutageStaleAfter.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	gaps := []PublicOutageSpan{}
	for rows.Next() {
		var g PublicOutageSpan
		if err := rows.Scan(&g.From, &g.To); err != nil {
			return nil, err
		}
		gaps = append(gaps, g)
	}
	return gaps, rows.Err()
}
