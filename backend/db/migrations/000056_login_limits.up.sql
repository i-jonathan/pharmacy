-- Sign-in limits (T-150). A wrong password adds a login_failure row; too many for one username or
-- one client address in the window locks it (login_lock) for a while. Rows a day old are removed
-- as new failures come in.
CREATE TABLE login_failure (
    id BIGSERIAL PRIMARY KEY,
    -- Lower-cased and trimmed, as typed: unknown usernames count too.
    username TEXT NOT NULL,
    -- Empty when the address isn't known (behind a proxy without TRUST_PROXY_HEADERS).
    client_addr TEXT NOT NULL DEFAULT '',
    failed_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX login_failure_username_idx ON login_failure (username, failed_at);
CREATE INDEX login_failure_client_addr_idx ON login_failure (client_addr, failed_at);
CREATE INDEX login_failure_failed_at_idx ON login_failure (failed_at);

-- key is "user:<username>" or "addr:<client address>".
CREATE TABLE login_lock (
    key TEXT PRIMARY KEY,
    locked_until TIMESTAMPTZ NOT NULL
);
