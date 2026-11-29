-- user_session: one row per sign-in, its id in the signed session cookie. Every request checks
-- its row is still open, so sign-out ends that one device on the server (a copy of the cookie
-- stops working), and an admin's "sign out everywhere" or a password reset ends all of a user's
-- rows. Rows are kept a week past their end and then deleted at a later sign-in.
CREATE TABLE user_session (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id integer NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    ended_at timestamptz
);

CREATE INDEX user_session_open_by_user ON user_session (user_id) WHERE ended_at IS NULL;
CREATE INDEX user_session_expires_at ON user_session (expires_at);
