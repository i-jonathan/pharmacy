package repository

import (
	"context"
	"database/sql"
	"errors"
	"pharmacy/internal/types"
	"time"

	"github.com/jmoiron/sqlx"
)

const backupRunColumns = `
    b.id, b.trigger, u.username AS requested_by, b.started_at, b.finished_at, b.status,
    b.file_name, b.size_bytes, b.copy_status, b.copy_error, b.error
FROM backup_run b
LEFT JOIN users u ON u.id = b.requested_by_id`

// CreateBackupRunTx stamps the run with startedAt, the server's clock, not the database's: the
// schedule and the warnings compare run times with the server's clock, and the two machines'
// clocks may differ.
func (r *repo) CreateBackupRunTx(
	ctx context.Context, tx *sqlx.Tx, trigger string, requestedBy int, startedAt time.Time,
) (int64, error) {
	var id int64
	err := tx.GetContext(ctx, &id, `INSERT INTO backup_run (trigger, requested_by_id, started_at)
		VALUES ($1, NULLIF($2, 0), $3) RETURNING id`, trigger, requestedBy, startedAt)
	return id, err
}

func (r *repo) FinishBackupRun(ctx context.Context, id int64, result types.BackupResult) error {
	_, err := r.Data.ExecContext(ctx, `
		UPDATE backup_run SET
		    status = $2, finished_at = now(), file_name = NULLIF($3, ''),
		    size_bytes = NULLIF($4::bigint, 0), copy_status = NULLIF($5, ''), copy_error = NULLIF($6, ''),
		    error = NULLIF($7, '')
		WHERE id = $1`,
		id, result.Status, result.FileName, result.SizeBytes, result.CopyStatus, result.CopyError,
		result.Error)
	return err
}

func (r *repo) FailUnfinishedBackupRuns(ctx context.Context, reason string) error {
	_, err := r.Data.ExecContext(ctx,
		`UPDATE backup_run SET status = 'failed', finished_at = now(), error = $1
		WHERE status = 'running'`, reason)
	return err
}

// FetchBackupRuns lists the newest runs in the order they were made (by id), so runs dated ahead
// by a wrong clock don't push today's off the list.
func (r *repo) FetchBackupRuns(ctx context.Context, limit int) ([]types.BackupRun, error) {
	runs := []types.BackupRun{}
	err := r.Data.SelectContext(
		ctx, &runs, `SELECT`+backupRunColumns+` ORDER BY b.id DESC LIMIT $1`, limit,
	)
	return runs, err
}

func (r *repo) FetchBackupRun(ctx context.Context, id int64) (types.BackupRun, error) {
	var run types.BackupRun
	err := r.Data.GetContext(ctx, &run, `SELECT`+backupRunColumns+` WHERE b.id = $1`, id)
	return run, err
}

// FetchLastOKBackupRun is the newest good run dated at or before now (the server's clock).
func (r *repo) FetchLastOKBackupRun(ctx context.Context, now time.Time) (*types.BackupRun, error) {
	return r.fetchOneBackupRun(ctx, `b.status = 'ok' AND b.started_at <= $1`, now)
}

// FetchLatestFinishedBackupRun is the newest finished run dated at or before now.
func (r *repo) FetchLatestFinishedBackupRun(
	ctx context.Context, now time.Time,
) (*types.BackupRun, error) {
	return r.fetchOneBackupRun(ctx, `b.status <> 'running' AND b.started_at <= $1`, now)
}

func (r *repo) fetchOneBackupRun(
	ctx context.Context, where string, now time.Time,
) (*types.BackupRun, error) {
	var run types.BackupRun
	err := r.Data.GetContext(ctx, &run, `SELECT`+backupRunColumns+` WHERE `+where+`
		ORDER BY b.started_at DESC, b.id DESC LIMIT 1`, now)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

// FetchBackupTimes reads the schedule's times against now, the server's clock: runs dated after
// it are left out of LastOK and flagged as Ahead.
func (r *repo) FetchBackupTimes(ctx context.Context, now time.Time) (types.BackupTimes, error) {
	var times types.BackupTimes
	err := r.Data.GetContext(ctx, &times, `
		SELECT
		    max(started_at) FILTER (WHERE status = 'ok' AND started_at <= $1) AS last_ok,
		    coalesce(bool_or(started_at > $1), false) AS ahead
		FROM backup_run`, now)
	return times, err
}

func (r *repo) FetchServerVersionNum(ctx context.Context) (int, error) {
	var version int
	err := r.Data.GetContext(ctx, &version, `SELECT current_setting('server_version_num')::int`)
	return version, err
}
