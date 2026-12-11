package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// Sign-in limits (T-150): see service/login_limits.go.

const advisoryLockQuery = `SELECT pg_advisory_xact_lock(hashtext($1))`

const clearAddrLocksQuery = `DELETE FROM login_lock WHERE key LIKE 'addr:%'`

const fetchLoginLockedUntilQuery = `
	SELECT MAX(locked_until) FROM login_lock WHERE key = ANY($1) AND locked_until > $2
`

const insertLoginFailureQuery = `
	INSERT INTO login_failure (username, client_addr, failed_at) VALUES ($1, $2, $3)
`

const pruneLoginFailuresQuery = `DELETE FROM login_failure WHERE failed_at < $1`

const pruneLoginLocksQuery = `DELETE FROM login_lock WHERE locked_until < $1`

const countUsernameFailuresQuery = `
	SELECT count(*) FROM login_failure WHERE username = $1 AND failed_at > $2
`

const countClientAddrFailuresQuery = `
	SELECT count(*) FROM login_failure WHERE client_addr = $1 AND failed_at > $2
`

const upsertLoginLockQuery = `
	INSERT INTO login_lock (key, locked_until) VALUES ($1, $2)
	ON CONFLICT (key) DO UPDATE SET locked_until = EXCLUDED.locked_until
`

const deleteUsernameFailuresQuery = `DELETE FROM login_failure WHERE username = $1`

const deleteClientAddrFailuresQuery = `DELETE FROM login_failure WHERE client_addr = $1`

const deleteLoginLockQuery = `DELETE FROM login_lock WHERE key = $1`

const userIDsByLoginNameQuery = `SELECT id FROM users WHERE lower(username) = $1 ORDER BY id`

const listUserLocksQuery = `SELECT key, locked_until FROM login_lock WHERE locked_until > $1`

// HoldLoginKeysTx makes concurrent sign-ins for the same keys wait for each other until tx
// ends, so a burst of guesses can't all pass the lock check before any is counted. Give the keys
// in the same order every time (username, then address).
func (r *repo) HoldLoginKeysTx(ctx context.Context, tx *sqlx.Tx, keys []string) error {
	for _, key := range keys {
		if _, err := tx.ExecContext(ctx, advisoryLockQuery, key); err != nil {
			return err
		}
	}
	return nil
}

// ClearAddrLoginLocks ends every pause on a client address and returns how many there were.
func (r *repo) ClearAddrLoginLocks(ctx context.Context) (int, error) {
	res, err := r.Data.ExecContext(ctx, clearAddrLocksQuery)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// FetchLoginLockedUntilTx returns the latest end of a lock on any of keys that is still running
// at now, or the zero time when none is.
func (r *repo) FetchLoginLockedUntilTx(
	ctx context.Context, tx *sqlx.Tx, keys []string, now time.Time,
) (time.Time, error) {
	var until sql.NullTime
	err := tx.GetContext(ctx, &until, fetchLoginLockedUntilQuery, pq.Array(keys), now)
	if err != nil || !until.Valid {
		return time.Time{}, err
	}
	return until.Time, nil
}

// RecordLoginFailureTx adds a failure and returns how many the username and the client address
// (0 when addr is empty) have had since since. Failures and locks older than prune are removed.
func (r *repo) RecordLoginFailureTx(
	ctx context.Context, tx *sqlx.Tx, username, addr string, at, since, prune time.Time,
) (int, int, error) {
	if _, err := tx.ExecContext(ctx, pruneLoginFailuresQuery, prune); err != nil {
		return 0, 0, err
	}
	if _, err := tx.ExecContext(ctx, pruneLoginLocksQuery, prune); err != nil {
		return 0, 0, err
	}
	if _, err := tx.ExecContext(ctx, insertLoginFailureQuery, username, addr, at); err != nil {
		return 0, 0, err
	}
	var userFails, addrFails int
	if err := tx.GetContext(
		ctx,
		&userFails,
		countUsernameFailuresQuery,
		username,
		since,
	); err != nil {
		return 0, 0, err
	}
	if addr != "" {
		err := tx.GetContext(ctx, &addrFails, countClientAddrFailuresQuery, addr, since)
		if err != nil {
			return 0, 0, err
		}
	}
	return userFails, addrFails, nil
}

// LockLoginTx locks key until until and clears the failures that led to it: username or addr,
// whichever is not empty.
func (r *repo) LockLoginTx(
	ctx context.Context, tx *sqlx.Tx, key, username, addr string, until time.Time,
) error {
	if _, err := tx.ExecContext(ctx, upsertLoginLockQuery, key, until); err != nil {
		return err
	}
	if username != "" {
		if _, err := tx.ExecContext(ctx, deleteUsernameFailuresQuery, username); err != nil {
			return err
		}
	}
	if addr != "" {
		if _, err := tx.ExecContext(ctx, deleteClientAddrFailuresQuery, addr); err != nil {
			return err
		}
	}
	return nil
}

// ClearUsernameLoginLimitTx removes a username's failures and lock (sign-in, admin unlock).
func (r *repo) ClearUsernameLoginLimitTx(
	ctx context.Context, tx *sqlx.Tx, key, username string,
) (bool, error) {
	if _, err := tx.ExecContext(ctx, deleteUsernameFailuresQuery, username); err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, deleteLoginLockQuery, key)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// FetchLoginLocks returns every lock still running at now, by key.
func (r *repo) FetchLoginLocks(ctx context.Context, now time.Time) (map[string]time.Time, error) {
	var rows []struct {
		Key         string    `db:"key"`
		LockedUntil time.Time `db:"locked_until"`
	}
	if err := r.Data.SelectContext(ctx, &rows, listUserLocksQuery, now); err != nil {
		return nil, err
	}
	locks := make(map[string]time.Time, len(rows))
	for _, row := range rows {
		locks[row.Key] = row.LockedUntil
	}
	return locks, nil
}

// FetchUserIDsByLoginNameTx returns the users a lower-cased username stands for (more than one
// only if two usernames differ just by case).
func (r *repo) FetchUserIDsByLoginNameTx(
	ctx context.Context, tx *sqlx.Tx, username string,
) ([]int, error) {
	var ids []int
	err := tx.SelectContext(ctx, &ids, userIDsByLoginNameQuery, username)
	return ids, err
}
