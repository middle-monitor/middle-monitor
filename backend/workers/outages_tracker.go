package workers

import (
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/lib/pq"

	"middle-monitor/backend/services"
)

const outagesTrackerInterval = 60 * time.Second

// StartOutagesTracker runs the public outage tracker when OUTAGES_TRACKER_ENABLED is true.
func StartOutagesTracker(db *sql.DB) {
	// Off by default: a self-hosted instance has no use for it.
	if os.Getenv("OUTAGES_TRACKER_ENABLED") != "true" {
		return
	}
	targets, err := services.LoadOutageTargets()
	if err != nil {
		slog.Error("outages tracker not started", "error", err)
		return
	}
	go func() {
		if !syncOutagesUntilReady(db, targets) {
			return
		}
		// Two loops: slow status pages must never delay or age the verdicts.
		go everyMinute(func() { pollOfficialStatuses(db, targets) })
		everyMinute(func() { evaluateOutages(db, time.Now().UTC()) })
	}()
}

// syncOutagesUntilReady retries the sync: the api applies migrations, so on a
// deploy the worker can start before the tables exist.
func syncOutagesUntilReady(db *sql.DB, targets []services.OutageTarget) bool {
	for {
		err := services.SyncOutageTargets(db, targets)
		if err == nil {
			slog.Info("outages tracker started", "targets", len(targets))
			return true
		}
		if errors.Is(err, services.ErrOutagesOrgSlugTaken) {
			slog.Error("outages tracker not started", "error", err)
			return false
		}
		slog.Warn("outages tracker sync failed, retrying", "error", err)
		time.Sleep(outagesTrackerInterval)
	}
}

func everyMinute(run func()) {
	ticker := time.NewTicker(outagesTrackerInterval)
	defer ticker.Stop()
	for {
		run()
		<-ticker.C
	}
}

// pollOfficialStatuses reads each status page once and records changes only.
func pollOfficialStatuses(db *sql.DB, targets []services.OutageTarget) {
	summaries := map[string][]byte{}
	for _, t := range targets {
		if t.StatusPage == "" {
			continue
		}
		url := services.OfficialStatusURL(t)
		summary, fetched := summaries[url]
		if !fetched {
			var err error
			if summary, err = services.FetchOfficialStatus(url); err != nil {
				slog.Warn("official status unavailable", "page", t.StatusPage, "error", err)
			}
			summaries[url] = summary
		}
		// A failed fetch is not a change of status at once: the last one stands
		// until it is stale, then reads unknown from the last successful read.
		if summary == nil {
			if err := markOfficialStale(db, t.Slug, time.Now().UTC()); err != nil {
				slog.Error("failed to mark official status stale", "target", t.Slug, "error", err)
			}
			continue
		}
		status := services.ReadOfficialStatus(t, summary)
		if err := recordOfficialStatus(db, t.Slug, status, time.Now().UTC()); err != nil {
			slog.Error("failed to record official status", "target", t.Slug, "error", err)
		}
		if status != services.OfficialIncident {
			continue
		}
		if title := services.ReadOfficialTitle(t, summary); title != "" {
			if err := recordOfficialTitle(db, t.Slug, title); err != nil {
				slog.Error("failed to record official title", "target", t.Slug, "error", err)
			}
		}
	}
}

func recordOfficialStatus(db *sql.DB, slug, status string, now time.Time) error {
	_, err := db.Exec(`
		WITH old AS (
			SELECT id, official_status FROM outage_targets WHERE slug = $1 FOR UPDATE
		), upd AS (
			UPDATE outage_targets t
			   SET official_status = $2::varchar, official_checked_at = $3::timestamptz,
			       official_changed_at = CASE WHEN old.official_status <> $2::varchar THEN $3::timestamptz ELSE t.official_changed_at END
			  FROM old WHERE t.id = old.id
			RETURNING t.id, old.official_status AS before
		)
		INSERT INTO outage_official_changes (target_id, status, changed_at)
		SELECT id, $2::varchar, $3::timestamptz FROM upd WHERE before <> $2::varchar`, slug, status, now)
	return err
}

// recordOfficialTitle names the current incident once: a page often turns the
// component before it posts the incident, and the first title then sticks.
func recordOfficialTitle(db *sql.DB, slug, title string) error {
	_, err := db.Exec(`
		UPDATE outage_official_changes SET title = $2
		 WHERE id = (SELECT c.id FROM outage_official_changes c JOIN outage_targets t ON t.id = c.target_id
		              WHERE t.slug = $1 ORDER BY c.changed_at DESC, c.id DESC LIMIT 1)
		   AND status = $3 AND title = ''`, slug, title, services.OfficialIncident)
	return err
}

// markOfficialStale records unknown, from the last successful read, once the page is stale.
func markOfficialStale(db *sql.DB, slug string, now time.Time) error {
	_, err := db.Exec(`
		WITH upd AS (
			UPDATE outage_targets
			   SET official_status = $2::varchar,
			       official_changed_at = COALESCE(official_checked_at, $3::timestamptz)
			 WHERE slug = $1 AND official_status <> $2::varchar
			   AND (official_checked_at IS NULL OR official_checked_at < $3::timestamptz - make_interval(secs => $4))
			RETURNING id, official_changed_at
		)
		INSERT INTO outage_official_changes (target_id, status, changed_at)
		SELECT id, $2::varchar, official_changed_at FROM upd`,
		slug, services.OfficialUnknown, now, services.OutageStaleAfter.Seconds())
	return err
}

// trackedTarget is a target with its latest samples.
type trackedTarget struct {
	id   int64
	slug string
	services.OutageTargetSamples
}

func evaluateOutages(db *sql.DB, now time.Time) {
	targets, err := loadTrackedTargets(db)
	if err != nil {
		slog.Error("failed to load outage targets", "error", err)
		return
	}
	samples := make([]services.OutageTargetSamples, len(targets))
	for i, t := range targets {
		samples[i] = t.OutageTargetSamples
	}
	verdict := services.MeasuredStates(samples, now)
	for i, state := range verdict.States {
		if err := applyOutageState(db, targets[i], state, now); err != nil {
			slog.Error("failed to apply outage state", "target_id", targets[i].id, "error", err)
		}
	}
	if err := recordBurst(db, targets, verdict, now); err != nil {
		slog.Error("failed to record outage burst", "error", err)
	}
	if err := acknowledgeOutages(db); err != nil {
		slog.Error("failed to acknowledge outages", "error", err)
	}
	// Beats only once something was measured: a failing evaluation is a gap too.
	if err := recordHeartbeat(db, now); err != nil {
		slog.Error("failed to record outages heartbeat", "error", err)
	}
}

func loadTrackedTargets(db *sql.DB) ([]trackedTarget, error) {
	rows, err := db.Query(`
		SELECT t.id, t.slug, t.control, t.measured_state, s.service_interval, r.status, r.message, r.timestamp
		  FROM outage_targets t
		  JOIN services s ON s.id = t.service_id
		  LEFT JOIN LATERAL (
		        SELECT status, message, timestamp FROM service_results
		         WHERE service_id = s.id ORDER BY timestamp DESC LIMIT 3
		       ) r ON true
		 ORDER BY t.id, r.timestamp DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var targets []trackedTarget
	for rows.Next() {
		var t trackedTarget
		var status, message sql.NullString
		var at sql.NullTime
		if err := rows.Scan(&t.id, &t.slug, &t.Control, &t.Previous, &t.IntervalSeconds, &status, &message, &at); err != nil {
			return nil, err
		}
		if n := len(targets); n == 0 || targets[n-1].id != t.id {
			targets = append(targets, t)
		}
		if at.Valid {
			last := &targets[len(targets)-1]
			last.Samples = append(last.Samples, services.OutageSample{
				At:     at.Time,
				Failed: status.String == "failure",
				Ours:   message.String == privateTargetMessage("HTTP") || services.OutageRateLimited(message.String),
			})
		}
	}
	return targets, rows.Err()
}

// recordHeartbeat beats once a minute and records the gap when beats were missed.
func recordHeartbeat(db *sql.DB, now time.Time) error {
	_, err := db.Exec(`
		WITH gap AS (
			INSERT INTO outage_tracker_gaps (started_at, ended_at)
			SELECT beat_at, $1::timestamptz FROM outage_tracker_heartbeat
			 WHERE beat_at < $1::timestamptz - make_interval(secs => $2)
		)
		INSERT INTO outage_tracker_heartbeat (id, beat_at) VALUES (TRUE, $1::timestamptz)
		ON CONFLICT (id) DO UPDATE SET beat_at = EXCLUDED.beat_at`, now, services.OutageStaleAfter.Seconds())
	return err
}

// applyOutageState stores the state, its change, and opens or closes the target's outage.
func applyOutageState(db *sql.DB, t trackedTarget, state string, now time.Time) error {
	runStart := services.OutageRunStart(t.Samples)
	// Up and outage date from their run, like the events; unknown from now.
	changedAt := now
	if state != services.MeasuredUnknown && !runStart.IsZero() {
		changedAt = runStart
	}
	_, err := db.Exec(`
		WITH old AS (
			SELECT id, measured_state FROM outage_targets WHERE id = $1 FOR UPDATE
		), upd AS (
			UPDATE outage_targets t SET measured_state = $2::varchar
			  FROM old WHERE t.id = old.id AND old.measured_state <> $2::varchar
			RETURNING t.id
		)
		INSERT INTO outage_measured_changes (target_id, state, changed_at)
		SELECT id, $2::varchar, GREATEST($3::timestamptz,
		       (SELECT max(changed_at) FROM outage_measured_changes WHERE target_id = $1))
		  FROM upd`, t.id, state, changedAt)
	if err != nil {
		return err
	}
	// No full run of samples behind the state: nothing to date an event with.
	if t.Control || runStart.IsZero() {
		return nil
	}
	switch state {
	case services.MeasuredOutage:
		_, err = db.Exec(`
			INSERT INTO outage_events (target_id, started_at) VALUES ($1, $2)
			ON CONFLICT (target_id) WHERE ended_at IS NULL DO NOTHING`, t.id, runStart)
	case services.MeasuredUp:
		_, err = db.Exec(`UPDATE outage_events SET ended_at = $2 WHERE target_id = $1 AND ended_at IS NULL`, t.id, runStart)
	}
	return err
}

// acknowledgeOutages dates each outage's acknowledgement from the official
// history: an incident already declared when it started, else the first one
// declared before it ended.
func acknowledgeOutages(db *sql.DB) error {
	_, err := db.Exec(`
		UPDATE outage_events e SET acknowledged_at = COALESCE(
			(SELECT p.changed_at FROM (
				SELECT status, changed_at FROM outage_official_changes
				 WHERE target_id = e.target_id AND changed_at <= e.started_at AND status <> $2
				 ORDER BY changed_at DESC LIMIT 1) p
			  WHERE p.status = $1),
			(SELECT min(changed_at) FROM outage_official_changes
			  WHERE target_id = e.target_id AND status = $1 AND changed_at > e.started_at
			    AND (e.ended_at IS NULL OR changed_at <= e.ended_at)))
		 WHERE e.acknowledged_at IS NULL
		   AND e.started_at > NOW() - INTERVAL '30 days'`, services.OfficialIncident, services.OfficialUnknown)
	return err
}

// recordBurst opens or extends the burst while one lasts, and ends it once the
// targets fail one by one again. A minute without controls says nothing either way.
func recordBurst(db *sql.DB, targets []trackedTarget, verdict services.OutageVerdict, now time.Time) error {
	if verdict.ControlsDown {
		return nil
	}
	if verdict.Burst == nil {
		_, err := db.Exec(`UPDATE outage_bursts SET ended_at = $1 WHERE ended_at IS NULL`, now)
		return err
	}
	slugs := make([]string, len(verdict.Burst))
	for i, idx := range verdict.Burst {
		slugs[i] = targets[idx].slug
	}
	_, err := db.Exec(`
		INSERT INTO outage_bursts (started_at, targets) VALUES ($1, $2)
		ON CONFLICT ((true)) WHERE ended_at IS NULL
		DO UPDATE SET targets = ARRAY(SELECT DISTINCT unnest(outage_bursts.targets || EXCLUDED.targets) ORDER BY 1)`,
		now, pq.Array(slugs))
	return err
}
