-- People who asked to hear about outages from /outages. Double opt-in: nothing
-- is sent but the confirmation until confirmed_at is set. The token is the
-- only credential, in the confirm and unsubscribe links.
CREATE TABLE IF NOT EXISTS outage_subscribers (
    id BIGSERIAL PRIMARY KEY,
    email TEXT NOT NULL UNIQUE,
    token TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    confirm_sent_at TIMESTAMPTZ,
    confirmed_at TIMESTAMPTZ,
    unsubscribed_at TIMESTAMPTZ
);
