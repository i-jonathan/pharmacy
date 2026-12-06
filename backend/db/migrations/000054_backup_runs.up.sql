-- backup_run: one row per backup attempt, made by the server's daily schedule or by an admin's
-- "Back up now". The Backups panel and the sidebar warning read it. The backup files themselves
-- live in the backup folders, not in the database.
CREATE TABLE backup_run (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    trigger text NOT NULL CHECK (trigger IN ('scheduled', 'manual')),
    requested_by_id integer REFERENCES users (id) ON DELETE SET NULL,
    started_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    status text NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'ok', 'failed')),
    file_name text,
    size_bytes bigint,
    -- copied, no_copy_dir, no_password or copy_failed; NULL until the copy step ran.
    copy_status text CHECK (copy_status IN ('copied', 'no_copy_dir', 'no_password', 'copy_failed')),
    copy_error text,
    error text,
    CHECK ((status = 'running') = (finished_at IS NULL))
);

CREATE INDEX backup_run_started_at ON backup_run (started_at DESC);
