package repository

import (
	"context"
	"database/sql"
	"errors"
	"pharmacy/internal/types"

	"github.com/jmoiron/sqlx"
)

const backupRunColumns = `
    b.id, b.trigger, u.username AS requested_by, b.started_at, b.finished_at, b.status,
    b.file_name, b.size_bytes, b.copy_status, b.copy_error, b.error
FROM backup_run b
LEFT JOIN users u ON u.id = b.requested_by_id`

func (r *repo) CreateBackupRunTx(
	ctx context.Context, tx *sqlx.Tx, trigger string, requestedBy int,
) (int64, error) {
	var id int64
	err := tx.GetContext(ctx, &id,
		`INSERT INTO backup_run (trigger, requested_by_id) VALUES ($1, NULLIF($2, 0)) RETURNING id`,
		trigger, requestedBy)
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

func (r *repo) FetchBackupRuns(ctx context.Context, limit int) ([]types.BackupRun, error) {
	runs := []types.BackupRun{}
	err := r.Data.SelectContext(ctx, &runs,
		`SELECT`+backupRunColumns+` ORDER BY b.started_at DESC, b.id DESC LIMIT $1`, limit)
	return runs, err
}

func (r *repo) FetchBackupRun(ctx context.Context, id int64) (types.BackupRun, error) {
	var run types.BackupRun
	err := r.Data.GetContext(ctx, &run, `SELECT`+backupRunColumns+` WHERE b.id = $1`, id)
	return run, err
}

func (r *repo) FetchLastOKBackupRun(ctx context.Context) (*types.BackupRun, error) {
	var run types.BackupRun
	err := r.Data.GetContext(
		ctx,
		&run,
		`SELECT`+backupRunColumns+` WHERE b.status = 'ok' ORDER BY b.started_at DESC, b.id DESC LIMIT 1`,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

func (r *repo) FetchBackupTimes(ctx context.Context) (types.BackupTimes, error) {
	var times types.BackupTimes
	err := r.Data.GetContext(ctx, &times, `
		SELECT
		    max(started_at) FILTER (WHERE status = 'ok') AS last_ok,
		    max(started_at) AS last_attempt
		FROM backup_run`)
	return times, err
}

func (r *repo) FetchServerVersionNum(ctx context.Context) (int, error) {
	var version int
	err := r.Data.GetContext(ctx, &version, `SELECT current_setting('server_version_num')::int`)
	return version, err
}
