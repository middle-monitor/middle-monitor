package services

import (
	"database/sql"
	"math"
	"time"

	"github.com/lib/pq"
)

const (
	outageSnapshotDays      = 30
	outageSnapshotMaxEvents = 500
	// The official status is polled every minute; past three missed polls it is not known.
	OutageStaleAfter = 3 * time.Minute
)

type OutageSnapshotTarget struct {
	Slug              string     `json:"slug"`
	Name              string     `json:"name"`
	Category          string     `json:"category"`
	Control           bool       `json:"control"`
	Measured          string     `json:"measured"`
	Official          string     `json:"official"`
	OfficialCheckedAt *time.Time `json:"official_checked_at,omitempty"`
}

type OutageSnapshotEvent struct {
	Slug           string     `json:"slug"`
	Name           string     `json:"name"`
	StartedAt      time.Time  `json:"started_at"`
	EndedAt        *time.Time `json:"ended_at,omitempty"`
	AcknowledgedAt *time.Time `json:"acknowledged_at,omitempty"`
	// Minutes the outage ran before the official page said anything, or for
	// its whole length when it never did.
	UnacknowledgedMinutes int `json:"unacknowledged_minutes"`
}

// OutageSnapshotBurst is many targets failing at once, held back from one site.
type OutageSnapshotBurst struct {
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Targets   []string   `json:"targets"`
}

// OutageSubscriberCounts splits the /outages signups by where they stand.
type OutageSubscriberCounts struct {
	Pending      int `json:"pending"`
	Confirmed    int `json:"confirmed"`
	Unsubscribed int `json:"unsubscribed"`
}

type OutageSnapshot struct {
	GeneratedAt time.Time              `json:"generated_at"`
	Targets     []OutageSnapshotTarget `json:"targets"`
	Events      []OutageSnapshotEvent  `json:"events"`
	Bursts      []OutageSnapshotBurst  `json:"bursts"`
	Subscribers OutageSubscriberCounts `json:"subscribers"`
}

// GetOutageSnapshot returns every target's current state and the last 30 days of outages.
func GetOutageSnapshot(db *sql.DB) (*OutageSnapshot, error) {
	now := time.Now().UTC()
	snap := &OutageSnapshot{GeneratedAt: now, Targets: []OutageSnapshotTarget{}, Events: []OutageSnapshotEvent{}}

	rows, err := db.Query(`
		SELECT slug, name, category, control, measured_state, official_status, official_checked_at
		  FROM outage_targets ORDER BY control, category, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t OutageSnapshotTarget
		var checked sql.NullTime
		if err := rows.Scan(&t.Slug, &t.Name, &t.Category, &t.Control, &t.Measured, &t.Official, &checked); err != nil {
			return nil, err
		}
		t.OfficialCheckedAt = nullTimeToPtr(checked)
		if !checked.Valid || now.Sub(checked.Time) > OutageStaleAfter {
			t.Official = OfficialUnknown
		}
		snap.Targets = append(snap.Targets, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	events, err := outageSnapshotEvents(db, now)
	if err != nil {
		return nil, err
	}
	snap.Events = events
	if snap.Bursts, err = outageSnapshotBursts(db); err != nil {
		return nil, err
	}
	err = db.QueryRow(`
		SELECT count(*) FILTER (WHERE confirmed_at IS NULL AND unsubscribed_at IS NULL),
		       count(*) FILTER (WHERE confirmed_at IS NOT NULL AND unsubscribed_at IS NULL),
		       count(*) FILTER (WHERE unsubscribed_at IS NOT NULL)
		  FROM outage_subscribers`).Scan(&snap.Subscribers.Pending, &snap.Subscribers.Confirmed, &snap.Subscribers.Unsubscribed)
	if err != nil {
		return nil, err
	}
	return snap, nil
}

func outageSnapshotBursts(db *sql.DB) ([]OutageSnapshotBurst, error) {
	rows, err := db.Query(`
		SELECT started_at, ended_at, targets FROM outage_bursts
		 WHERE started_at > NOW() - make_interval(days => $1)
		 ORDER BY started_at DESC LIMIT $2`, outageSnapshotDays, outageSnapshotMaxEvents)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	bursts := []OutageSnapshotBurst{}
	for rows.Next() {
		var b OutageSnapshotBurst
		var ended sql.NullTime
		if err := rows.Scan(&b.StartedAt, &ended, pq.Array(&b.Targets)); err != nil {
			return nil, err
		}
		b.EndedAt = nullTimeToPtr(ended)
		bursts = append(bursts, b)
	}
	return bursts, rows.Err()
}

func outageSnapshotEvents(db *sql.DB, now time.Time) ([]OutageSnapshotEvent, error) {
	rows, err := db.Query(`
		SELECT t.slug, t.name, e.started_at, e.ended_at, e.acknowledged_at
		  FROM outage_events e JOIN outage_targets t ON t.id = e.target_id
		 WHERE e.started_at > NOW() - make_interval(days => $1)
		 ORDER BY e.started_at DESC LIMIT $2`, outageSnapshotDays, outageSnapshotMaxEvents)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := []OutageSnapshotEvent{}
	for rows.Next() {
		var e OutageSnapshotEvent
		var ended, acked sql.NullTime
		if err := rows.Scan(&e.Slug, &e.Name, &e.StartedAt, &ended, &acked); err != nil {
			return nil, err
		}
		e.EndedAt, e.AcknowledgedAt = nullTimeToPtr(ended), nullTimeToPtr(acked)
		e.UnacknowledgedMinutes = unacknowledgedMinutes(e, now)
		events = append(events, e)
	}
	return events, rows.Err()
}

// unacknowledgedMinutes runs from the measured start to the acknowledgement, the end or now.
func unacknowledgedMinutes(e OutageSnapshotEvent, now time.Time) int {
	until := now
	if e.EndedAt != nil {
		until = *e.EndedAt
	}
	if e.AcknowledgedAt != nil && e.AcknowledgedAt.Before(until) {
		until = *e.AcknowledgedAt
	}
	if !until.After(e.StartedAt) {
		return 0
	}
	return int(math.Ceil(until.Sub(e.StartedAt).Minutes()))
}
