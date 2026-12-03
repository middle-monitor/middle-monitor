-- Public tracker timelines: what we measured, and when we could not measure.
-- Only changes of the measured state are kept, like outage_official_changes.
CREATE TABLE IF NOT EXISTS outage_measured_changes (
    id BIGSERIAL PRIMARY KEY,
    target_id INTEGER NOT NULL REFERENCES outage_targets(id) ON DELETE CASCADE,
    state VARCHAR(16) NOT NULL,
    changed_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_outage_measured_changes_target
    ON outage_measured_changes (target_id, changed_at DESC);

-- The history starts with the state each target has now.
INSERT INTO outage_measured_changes (target_id, state, changed_at)
SELECT id, measured_state, NOW() FROM outage_targets;

-- The tracker beats once a minute. A missed beat means the worker or the whole
-- box was down: nothing was measured or read, whatever the last states say.
CREATE TABLE IF NOT EXISTS outage_tracker_heartbeat (
    id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
    beat_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE IF NOT EXISTS outage_tracker_gaps (
    id BIGSERIAL PRIMARY KEY,
    started_at TIMESTAMPTZ NOT NULL,
    ended_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_outage_tracker_gaps_ended
    ON outage_tracker_gaps (ended_at DESC);
