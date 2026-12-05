-- Uptime Roast: public one-shot roasts and the 7-day watches that follow them.
CREATE TABLE IF NOT EXISTS roasts (
    id BIGSERIAL PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    kind TEXT NOT NULL,
    url TEXT NOT NULL,
    score INTEGER NOT NULL,
    details JSONB NOT NULL,
    polite BOOLEAN NOT NULL DEFAULT FALSE,
    roast_text TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS roasts_url_created ON roasts (url, polite, created_at DESC);

CREATE TABLE IF NOT EXISTS roast_watches (
    id BIGSERIAL PRIMARY KEY,
    email TEXT NOT NULL,
    token TEXT NOT NULL UNIQUE,
    roast_id BIGINT NOT NULL REFERENCES roasts(id) ON DELETE CASCADE,
    url TEXT NOT NULL,
    expected_status INTEGER,
    service_id INTEGER REFERENCES services(id) ON DELETE SET NULL,
    report_roast_id BIGINT REFERENCES roasts(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    confirm_sent_at TIMESTAMPTZ,
    started_at TIMESTAMPTZ,
    report_sent_at TIMESTAMPTZ,
    unsubscribed_at TIMESTAMPTZ
);
-- One open watch per address: the public form must not fan out to many sites.
CREATE UNIQUE INDEX IF NOT EXISTS roast_watches_open_email ON roast_watches (email)
    WHERE report_sent_at IS NULL AND unsubscribed_at IS NULL;
