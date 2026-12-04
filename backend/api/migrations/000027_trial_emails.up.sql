-- When each trial lifecycle email went out, so the worker sends it once per organization.
ALTER TABLE organizations ADD COLUMN IF NOT EXISTS trial_reminder_sent_at TIMESTAMP;
ALTER TABLE organizations ADD COLUMN IF NOT EXISTS trial_ended_sent_at TIMESTAMP;
