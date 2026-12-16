-- What the status page called the incident, when its answer names one.
ALTER TABLE outage_official_changes ADD COLUMN IF NOT EXISTS title TEXT NOT NULL DEFAULT '';
