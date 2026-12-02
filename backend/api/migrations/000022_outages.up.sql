-- Public outage tracker (/outages): popular services measured by plain HTTP
-- checks of a dedicated organization and compared with their official status
-- page. The target list itself is versioned in services/outages_targets.yaml.
CREATE TABLE IF NOT EXISTS outage_targets (
    id SERIAL PRIMARY KEY,
    slug VARCHAR(64) NOT NULL UNIQUE,
    name VARCHAR(255) NOT NULL,
    category VARCHAR(32) NOT NULL,
    -- Control targets almost never fail: when they do, the fault is ours.
    control BOOLEAN NOT NULL DEFAULT FALSE,
    service_id INTEGER NOT NULL REFERENCES services(id) ON DELETE CASCADE,
    -- up, outage or unknown, as the verdict engine last decided it.
    measured_state VARCHAR(16) NOT NULL DEFAULT 'unknown',
    official_status VARCHAR(16) NOT NULL DEFAULT 'unknown',
    official_checked_at TIMESTAMPTZ,
    official_changed_at TIMESTAMPTZ
);

-- Only changes of the official status are kept, not every poll.
CREATE TABLE IF NOT EXISTS outage_official_changes (
    id BIGSERIAL PRIMARY KEY,
    target_id INTEGER NOT NULL REFERENCES outage_targets(id) ON DELETE CASCADE,
    status VARCHAR(16) NOT NULL,
    changed_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_outage_official_changes_target
    ON outage_official_changes (target_id, changed_at DESC);

-- Outages we measured. acknowledged_at is when the official page first showed
-- the service as not operational, which is what "time to acknowledge" counts.
CREATE TABLE IF NOT EXISTS outage_events (
    id BIGSERIAL PRIMARY KEY,
    target_id INTEGER NOT NULL REFERENCES outage_targets(id) ON DELETE CASCADE,
    started_at TIMESTAMPTZ NOT NULL,
    ended_at TIMESTAMPTZ,
    acknowledged_at TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_outage_events_open
    ON outage_events (target_id) WHERE ended_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_outage_events_started
    ON outage_events (started_at DESC);

-- Many targets failing in the same minute: our network or a shared provider.
-- Nothing is published from one site; the burst is kept, with every target it
-- caught, so a second site or the official pages can tell which it was.
CREATE TABLE IF NOT EXISTS outage_bursts (
    id BIGSERIAL PRIMARY KEY,
    started_at TIMESTAMPTZ NOT NULL,
    ended_at TIMESTAMPTZ,
    targets TEXT[] NOT NULL DEFAULT '{}'
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_outage_bursts_open
    ON outage_bursts ((true)) WHERE ended_at IS NULL;
