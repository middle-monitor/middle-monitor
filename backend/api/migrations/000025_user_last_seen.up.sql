-- When a user last used the dashboard; last_login_at only moves on a password login.
ALTER TABLE users ADD COLUMN IF NOT EXISTS last_seen_at TIMESTAMP;
