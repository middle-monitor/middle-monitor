-- The GitHub account a user signs in with, so a changed GitHub email still finds them.
ALTER TABLE users ADD COLUMN IF NOT EXISTS github_id BIGINT UNIQUE;
