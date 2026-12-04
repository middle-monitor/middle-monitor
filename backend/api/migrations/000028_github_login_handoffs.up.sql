-- One-time codes that hand a GitHub sign-in to the browser. Shared by every api
-- replica; only the code's hash and the user to sign in are kept, never tokens.
CREATE TABLE IF NOT EXISTS github_login_handoffs (
    code_hash  TEXT PRIMARY KEY,
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created    BOOLEAN NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_github_login_handoffs_expires_at ON github_login_handoffs (expires_at);
