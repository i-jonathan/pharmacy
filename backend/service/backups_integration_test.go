package service_test

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"pharmacy/internal/backup"
	"pharmacy/internal/testdb"
	"pharmacy/internal/types"
	"pharmacy/repository"
	"pharmacy/service"
)

// These make a real backup with pg_dump and restore it the way docs/backups.md says: the plain
// backup with pg_restore, and the encrypted copy decrypted and piped straight into pg_restore
// (`age -d <copy> | pg_restore ...`). They need pg_dump and pg_restore at least as new as the
// test server, on PATH or in PG_BIN_DIR. Without them the test is skipped, unless PG_BIN_DIR
// is set (as in CI), where missing tools are a failure.

func TestBackupRestoresIntoAnEmptyDatabase(t *testing.T) {
	db := testdb.New(t, 0)
	db.MustExec(`INSERT INTO users (username, password) VALUES ('tester', 'x')`)
	db.MustExec(`INSERT INTO supplier (name) VALUES ('Emzor'), ('Fidson')`)

	conn := connOf(t, db)
	tools := pgTools(t, db)
	dir, copyDir := t.TempDir(), t.TempDir()
	svc := service.NewBackupService(repository.NewStore(db), service.BackupConfig{
		Enabled: true, Dir: dir, CopyDir: copyDir, Password: "restore test", KeepDays: 14,
		PgBinDir: os.Getenv("PG_BIN_DIR"), Conn: conn,
	})

	started, err := svc.RunNow(context.Background(), userID(t, db))
	if err != nil {
		t.Fatal(err)
	}
	run := waitForRun(t, db, started.ID)
	if run.Status != types.BackupStatusOK || run.CopyStatus == nil ||
		*run.CopyStatus != types.BackupCopied {
		t.Fatalf("expected an ok, copied backup, got %+v (error %v, copy error %v)",
			run, deref(run.Error), deref(run.CopyError))
	}
	plain := filepath.Join(dir, *run.FileName)
	encrypted := filepath.Join(copyDir, strings.TrimSuffix(*run.FileName, ".dump")+".dump.age")

	// The plain backup, on the same machine.
	restored := emptyDatabase(t, db)
	pgRestore(t, tools, conn, restored, nil, plain)
	sameRows(t, db, reconnect(t, db, restored))

	// The encrypted copy, decrypted on the way into pg_restore.
	f, err := os.Open(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(backup.Decrypt(pw, f, "restore test")) }()
	fromCopy := emptyDatabase(t, db)
	pgRestore(t, tools, conn, fromCopy, pr, "")
	sameRows(t, db, reconnect(t, db, fromCopy))
}

// pgTools finds pg_dump/pg_restore new enough for the test server.
func pgTools(t *testing.T, db *sqlx.DB) backup.Tools {
	t.Helper()
	stop := t.Skipf
	if os.Getenv("PG_BIN_DIR") != "" {
		stop = t.Fatalf
	}
	found, err := backup.FindTools(os.Getenv("PG_BIN_DIR"), backup.DefaultToolEnv())
	if err != nil {
		stop("%v", err)
	}
	var server int
	if err := db.Get(&server, `SELECT current_setting('server_version_num')::int`); err != nil {
		t.Fatal(err)
	}
	for _, tools := range found {
		major, _, err := backup.ToolVersion(context.Background(), backup.ExecRunner{}, tools.PgDump)
		if err == nil && backup.CheckVersion(major, server) == nil {
			return tools
		}
	}
	stop("no pg_dump new enough for the PostgreSQL %d test server", server/10000)
	return backup.Tools{}
}

// waitForRun waits for a backup started by Back up now to finish, as the panel does.
func waitForRun(t *testing.T, db *sqlx.DB, id int64) types.BackupRun {
	t.Helper()
	store := repository.NewStore(db)
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		run, err := store.FetchBackupRun(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if run.Status != types.BackupStatusRunning {
			return run
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the backup didn't finish within 2 minutes")
	return types.BackupRun{}
}

func TestABackupOfOverTwoGigabytesIsRecorded(t *testing.T) {
	db := testdb.New(t, 0)
	store := repository.NewStore(db)
	tx, err := store.BeginTx(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.CreateBackupRunTx(
		context.Background(), tx, types.BackupTriggerScheduled, 0, time.Now(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CommitTx(tx); err != nil {
		t.Fatal(err)
	}
	err = store.FinishBackupRun(context.Background(), id, types.BackupResult{
		Status: types.BackupStatusOK, FileName: "pharmacy-20261206-101500.dump",
		SizeBytes: 3_000_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.FetchBackupRun(context.Background(), id)
	if err != nil || run.SizeBytes == nil || *run.SizeBytes != 3_000_000_000 {
		t.Fatalf("got %+v, %v", run.SizeBytes, err)
	}
}

func TestARunIsStampedWithTheServersClock(t *testing.T) {
	db := testdb.New(t, 0)
	store := repository.NewStore(db)
	stamp := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC) // not the database's now()
	tx, err := store.BeginTx(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.CreateBackupRunTx(
		context.Background(), tx, types.BackupTriggerManual, 0, stamp,
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CommitTx(tx); err != nil {
		t.Fatal(err)
	}
	run, err := store.FetchBackupRun(context.Background(), id)
	if err != nil || !run.StartedAt.Equal(stamp) {
		t.Fatalf("expected started_at %v, got %v (%v)", stamp, run.StartedAt, err)
	}
}

func TestRunsDatedAheadAreLeftOutOfTheSchedule(t *testing.T) {
	db := testdb.New(t, 0)
	store := repository.NewStore(db)
	db.MustExec(`INSERT INTO backup_run (trigger, started_at, finished_at, status)
		VALUES ('scheduled', now() + interval '30 days', now() + interval '30 days', 'ok'),
		       ('scheduled', now() - interval '1 day', now() - interval '1 day', 'ok')`)
	now := time.Now()
	times, err := store.FetchBackupTimes(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	if !times.Ahead || times.LastOK == nil || times.LastOK.After(now) {
		t.Fatalf("expected yesterday's run as the last, and ahead set, got %+v", times)
	}
	last, err := store.FetchLastOKBackupRun(context.Background(), now)
	if err != nil || last == nil || last.StartedAt.After(now) {
		t.Fatalf("the last good backup must not be the one dated ahead, got %+v, %v", last, err)
	}
	latest, err := store.FetchLatestFinishedBackupRun(context.Background(), now)
	if err != nil || latest == nil || latest.StartedAt.After(now) {
		t.Fatalf(
			"the latest finished run must not be the one dated ahead, got %+v, %v", latest, err,
		)
	}
	// The list is in the order runs were made, so runs dated ahead don't push today's off it.
	runs, err := store.FetchBackupRuns(context.Background(), 1)
	if err != nil || len(runs) != 1 || runs[0].StartedAt.After(now) {
		t.Fatalf("expected the run made last first, got %+v, %v", runs, err)
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func userID(t *testing.T, db *sqlx.DB) int {
	t.Helper()
	var id int
	if err := db.Get(&id, `SELECT id FROM users WHERE username = 'tester'`); err != nil {
		t.Fatal(err)
	}
	return id
}

// connOf is how pg_dump reaches the test database.
func connOf(t *testing.T, db *sqlx.DB) backup.Conn {
	t.Helper()
	u, err := url.Parse(os.Getenv("PHARMACY_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	password, _ := u.User.Password()
	var name string
	if err := db.Get(&name, `SELECT current_database()`); err != nil {
		t.Fatal(err)
	}
	return backup.Conn{
		Host: u.Hostname(), Port: u.Port(), User: u.User.Username(), Password: password, Name: name,
	}
}

// emptyDatabase creates a database with nothing in it, dropped when the test ends.
func emptyDatabase(t *testing.T, db *sqlx.DB) string {
	t.Helper()
	name := fmt.Sprintf("pharmacy_restore_%d", time.Now().UnixNano())
	db.MustExec(`CREATE DATABASE ` + name)
	t.Cleanup(func() { db.Exec(`DROP DATABASE IF EXISTS ` + name + ` WITH (FORCE)`) })
	return name
}

func reconnect(t *testing.T, db *sqlx.DB, name string) *sqlx.DB {
	t.Helper()
	u, err := url.Parse(os.Getenv("PHARMACY_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	other, err := sqlx.Connect("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	return other
}

// pgRestore runs the restore command docs/backups.md gives, from file or, when file is "",
// from stdin.
func pgRestore(
	t *testing.T, tools backup.Tools, conn backup.Conn, into string, stdin io.Reader, file string,
) {
	t.Helper()
	args := []string{
		"--no-owner", "--no-password", "--exit-on-error",
		"--host", conn.Host, "--port", conn.Port, "--username", conn.User, "--dbname", into,
	}
	if file != "" {
		args = append(args, file)
	}
	cmd := exec.Command(tools.PgRestore, args...)
	cmd.Env = append(os.Environ(), "PGPASSWORD="+conn.Password)
	cmd.Stdin = stdin
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pg_restore: %v\n%s", err, out)
	}
}

// sameRows checks every table has the same number of rows in both databases.
func sameRows(t *testing.T, want, got *sqlx.DB) {
	t.Helper()
	var tables []string
	err := want.Select(&tables, `SELECT table_name FROM information_schema.tables
		WHERE table_schema = 'public' AND table_type = 'BASE TABLE' ORDER BY table_name`)
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) < 20 {
		t.Fatalf("expected the whole schema, found %d tables", len(tables))
	}
	for _, table := range tables {
		if table == "backup_run" {
			// Left out of backups on purpose: it holds the run making the backup as running.
			var n int
			if err := got.Get(&n, `SELECT count(*) FROM backup_run`); err != nil || n != 0 {
				t.Errorf("backup_run should restore empty, got %d rows (%v)", n, err)
			}
			continue
		}
		var a, b int
		q := `SELECT count(*) FROM "` + table + `"`
		if err := want.Get(&a, q); err != nil {
			t.Fatal(err)
		}
		if err := got.Get(&b, q); err != nil {
			t.Fatalf("table %s missing after restore: %v", table, err)
		}
		if a != b {
			t.Errorf("table %s: %d rows, %d after restore", table, a, b)
		}
	}
}
