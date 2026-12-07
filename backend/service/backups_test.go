package service

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"pharmacy/httperror"
	"pharmacy/internal/backup"
	"pharmacy/internal/types"
	"pharmacy/repository"

	"github.com/jmoiron/sqlx"
)

type fakeBackupRepo struct {
	repository.PharmacyRepository
	mu        sync.Mutex
	nextID    int64
	created   []string
	requested []int
	finished  map[int64]types.BackupResult
	audits    []types.AuditEntry
	serverNum int
	// finishFails makes the first FinishBackupRun calls fail, as the database would.
	finishFails int
}

func (r *fakeBackupRepo) BeginTx(context.Context) (*sqlx.Tx, error) { return nil, nil }
func (r *fakeBackupRepo) CommitTx(*sqlx.Tx) error                   { return nil }
func (r *fakeBackupRepo) RollbackTx(*sqlx.Tx)                       {}

func (r *fakeBackupRepo) CreateBackupRunTx(
	_ context.Context, _ *sqlx.Tx, trigger string, requestedBy int, _ time.Time,
) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextID++
	r.created = append(r.created, trigger)
	r.requested = append(r.requested, requestedBy)
	return r.nextID, nil
}

func (r *fakeBackupRepo) FetchBackupRun(_ context.Context, id int64) (types.BackupRun, error) {
	return types.BackupRun{ID: id, Status: types.BackupStatusRunning}, nil
}

func (r *fakeBackupRepo) FinishBackupRun(
	ctx context.Context, id int64, res types.BackupResult,
) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err // as the database driver would
	}
	if r.finishFails > 0 {
		r.finishFails--
		return errors.New("ERROR: invalid byte sequence for encoding \"UTF8\"")
	}
	if r.finished == nil {
		r.finished = map[int64]types.BackupResult{}
	}
	r.finished[id] = res
	return nil
}

func (r *fakeBackupRepo) InsertAuditLogTx(_ context.Context, _ *sqlx.Tx, e types.AuditEntry) error {
	r.audits = append(r.audits, e)
	return nil
}

func (r *fakeBackupRepo) FetchServerVersionNum(context.Context) (int, error) {
	return r.serverNum, nil
}

func (r *fakeBackupRepo) result(t *testing.T, id int64) types.BackupResult {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.finished[id]
}

// runNow presses Back up now and waits for the backup to finish.
func runNow(t *testing.T, s *backupService, userID int) {
	t.Helper()
	run, err := s.RunNow(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != types.BackupStatusRunning {
		t.Fatalf("Back up now should answer at once with the run still going, got %+v", run)
	}
	waitIdle(s)
}

func waitIdle(s *backupService) {
	for s.Running() {
		time.Sleep(time.Millisecond)
	}
}

// pgFake plays pg_dump and pg_restore for the service tests.
type pgFake struct {
	version string
	// versions, when set, gives each pg_dump path its own version.
	versions map[string]string
	dumpErr  error
	block    chan struct{} // when set, pg_dump waits on it
	// untilCancelled makes pg_dump run until its context ends, as a long dump killed by it would.
	untilCancelled chan struct{}
	// copyUntilCancelled does the same for the read-back of the encrypted copy.
	copyUntilCancelled chan struct{}
	dumpedBy           string
}

func (p *pgFake) Run(ctx context.Context, cmd backup.Command) error {
	if slices.Contains(cmd.Args, "--version") {
		v := p.version
		if p.versions != nil {
			v = p.versions[cmd.Path]
		}
		_, err := io.WriteString(cmd.Stdout, v)
		return err
	}
	switch toolName(cmd.Path) {
	case "pg_dump":
		if p.block != nil {
			<-p.block
		}
		if p.untilCancelled != nil {
			close(p.untilCancelled)
			<-ctx.Done()
			return ctx.Err()
		}
		if p.dumpErr != nil {
			return p.dumpErr
		}
		p.dumpedBy = cmd.Path
		out := cmd.Args[slices.Index(cmd.Args, "-f")+1]
		return os.WriteFile(out, []byte("PGDMP dump"), 0o600)
	case "pg_restore":
		if cmd.Stdin != nil {
			if p.copyUntilCancelled != nil {
				close(p.copyUntilCancelled)
				<-ctx.Done()
				return ctx.Err()
			}
			_, err := io.Copy(io.Discard, cmd.Stdin)
			return err
		}
		return nil
	}
	return errors.New("unexpected " + cmd.Path)
}

// toolName is "pg_dump" for /x/pg_dump and C:\\x\\pg_dump.exe alike, on any test machine.
func toolName(path string) string {
	return strings.TrimSuffix(path[strings.LastIndexAny(path, `\/`)+1:], ".exe")
}

func newBackupTestService(
	t *testing.T, cfg BackupConfig,
) (*backupService, *fakeBackupRepo, *pgFake) {
	t.Helper()
	repo := &fakeBackupRepo{serverNum: 180006}
	pg := &pgFake{version: "pg_dump (PostgreSQL) 18.6\n"}
	if cfg.Dir == "" {
		cfg.Dir = t.TempDir()
	}
	cfg.Enabled = true
	if cfg.KeepDays == 0 {
		cfg.KeepDays = 14
	}
	cfg.PgBinDir = "/pg/bin"
	s := NewBackupService(repo, cfg)
	s.runner = pg
	s.toolEnv = backup.ToolEnv{GOOS: "linux", Exists: func(string) bool { return true }}
	s.workFactor = 10
	return s, repo, pg
}

func TestManualBackupIsRecordedCopiedAndAudited(t *testing.T) {
	copyDir := t.TempDir()
	s, repo, _ := newBackupTestService(t, BackupConfig{CopyDir: copyDir, Password: "pw"})

	runNow(t, s, 7)
	res := repo.result(t, 1)
	if res.Status != types.BackupStatusOK || res.CopyStatus != types.BackupCopied {
		t.Fatalf("expected ok and copied, got %+v", res)
	}
	if !strings.HasPrefix(res.FileName, "pharmacy-") || res.SizeBytes == 0 {
		t.Fatalf("expected the file name and size, got %+v", res)
	}
	if entries, _ := os.ReadDir(copyDir); len(entries) != 1 ||
		!strings.HasSuffix(entries[0].Name(), ".dump.age") {
		t.Fatalf("expected one encrypted copy, got %v", entries)
	}
	if repo.created[0] != types.BackupTriggerManual || repo.requested[0] != 7 {
		t.Fatalf("expected a manual run by user 7, got %v %v", repo.created, repo.requested)
	}
	if len(repo.audits) != 1 || repo.audits[0].Action != "run_requested" ||
		repo.audits[0].ActorID != 7 || repo.audits[0].EntityType != "backup" {
		t.Fatalf("expected one backup/run_requested audit entry by 7, got %+v", repo.audits)
	}
}

func TestScheduledBackupIsNotAudited(t *testing.T) {
	s, repo, _ := newBackupTestService(t, BackupConfig{})
	if err := s.RunScheduled(context.Background()); err != nil {
		t.Fatal(err)
	}
	if repo.result(t, 1).Status != types.BackupStatusOK {
		t.Fatalf("the scheduled backup should be done when RunScheduled returns")
	}
	if repo.created[0] != types.BackupTriggerScheduled || repo.requested[0] != 0 {
		t.Fatalf("expected a scheduled run with nobody asking, got %v %v",
			repo.created, repo.requested)
	}
	if len(repo.audits) != 0 {
		t.Fatalf("the schedule writes no audit entries, got %+v", repo.audits)
	}
}

func TestCopyOutcomes(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "unplugged")
	cases := []struct {
		name    string
		cfg     BackupConfig
		want    string
		wantErr string
	}{
		{"no copy folder", BackupConfig{}, types.BackupNoCopyDir, ""},
		{"no password", BackupConfig{CopyDir: t.TempDir()}, types.BackupNoPassword, ""},
		{"drive unplugged", BackupConfig{CopyDir: missing, Password: "pw"}, types.BackupCopyFailed,
			"plugged in"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, repo, _ := newBackupTestService(t, c.cfg)
			runNow(t, s, 1)
			res := repo.result(t, 1)
			if res.Status != types.BackupStatusOK {
				t.Fatalf("the backup itself still succeeded, got %+v", res)
			}
			if res.CopyStatus != c.want || !strings.Contains(res.CopyError, c.wantErr) {
				t.Fatalf("expected %s (%q), got %+v", c.want, c.wantErr, res)
			}
		})
	}
}

func TestFailedDumpIsRecorded(t *testing.T) {
	s, repo, pg := newBackupTestService(t, BackupConfig{})
	pg.dumpErr = errors.New("pg_dump: connection refused")
	runNow(t, s, 1) // a failed backup is a recorded outcome, not a failed request
	res := repo.result(t, 1)
	if res.Status != types.BackupStatusFailed ||
		!strings.Contains(res.Error, "connection refused") {
		t.Fatalf("expected the failure recorded, got %+v", res)
	}
}

func TestToolOlderThanTheServerIsRecorded(t *testing.T) {
	s, repo, pg := newBackupTestService(t, BackupConfig{})
	pg.version = "pg_dump (PostgreSQL) 16.4\n"
	runNow(t, s, 1)
	if res := repo.result(t, 1); res.Status != types.BackupStatusFailed ||
		!strings.Contains(res.Error, "PostgreSQL 18 tools") {
		t.Fatalf("expected advice to install the 18 tools, got %+v", res)
	}
}

func TestOneBackupAtATime(t *testing.T) {
	s, _, pg := newBackupTestService(t, BackupConfig{})
	pg.block = make(chan struct{})
	if _, err := s.RunNow(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if err := s.RunScheduled(context.Background()); err == nil {
		t.Fatal("the schedule must not start a second backup either")
	}

	_, err := s.RunNow(context.Background(), 1)
	var httpErr *httperror.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Code != 409 || httpErr.Reason != "backup_running" {
		t.Fatalf("expected 409 backup_running, got %v", err)
	}
	close(pg.block)
	waitIdle(s)
	if _, err := s.RunNow(context.Background(), 1); err != nil {
		t.Fatal("once it is done, another may start:", err)
	}
	waitIdle(s)
}

func TestAnOldPgDumpOnPathIsPassedOver(t *testing.T) {
	s, repo, pg := newBackupTestService(t, BackupConfig{})
	s.cfg.PgBinDir = ""
	s.toolEnv = backup.ToolEnv{
		GOOS: "windows",
		LookPath: func(name string) (string, error) {
			return `C:\old\` + name + ".exe", nil
		},
		Glob:   func(string) ([]string, error) { return []string{`C:\Program Files\PostgreSQL\18`}, nil },
		Exists: func(string) bool { return true },
	}
	newer := `C:\Program Files\PostgreSQL\18\bin\pg_dump.exe`
	pg.versions = map[string]string{
		`C:\old\pg_dump.exe`:    "pg_dump (PostgreSQL) 14.2\n",
		`C:\old\pg_restore.exe`: "pg_restore (PostgreSQL) 14.2\n",
		newer:                   "pg_dump (PostgreSQL) 18.6\n",
		`C:\Program Files\PostgreSQL\18\bin\pg_restore.exe`: "pg_restore (PostgreSQL) 18.6\n",
	}
	runNow(t, s, 1)
	if res := repo.result(t, 1); res.Status != types.BackupStatusOK || pg.dumpedBy != newer {
		t.Fatalf("expected the 18 install used, got %+v by %s", res, pg.dumpedBy)
	}
}

func TestAPgRestoreOlderThanPgDumpIsRefused(t *testing.T) {
	s, repo, pg := newBackupTestService(t, BackupConfig{})
	pg.versions = map[string]string{
		"/pg/bin/pg_dump":    "pg_dump (PostgreSQL) 18.6\n",
		"/pg/bin/pg_restore": "pg_restore (PostgreSQL) 15.3\n",
	}
	runNow(t, s, 1)
	res := repo.result(t, 1)
	if res.Status != types.BackupStatusFailed ||
		!strings.Contains(
			res.Error, "pg_restore 15",
		) || !strings.Contains(res.Error, "pg_dump 18") {
		t.Fatalf("expected the mismatched pg_restore named, got %+v", res)
	}
}

func TestOverdueIsOnlyAmberWhileTheServerIsStartingUp(t *testing.T) {
	now := time.Date(2026, 12, 7, 8, 5, 0, 0, time.Local)
	friday := now.Add(-62 * time.Hour)
	ok := &types.BackupRun{Status: types.BackupStatusOK, StartedAt: friday}
	if w := backupWarning(
		now, backupState{enabled: true, startingUp: true}, ok, ok,
	); w.Level != "warning" ||
		!strings.Contains(w.Message, "starts a few minutes") {
		t.Fatalf("opening after the weekend should be amber, got %+v", w)
	}
	if w := backupWarning(now, backupState{enabled: true}, ok, ok); w.Level != "error" {
		t.Fatalf("once the first attempt had its chance it is red, got %+v", w)
	}

	s, _, _ := newBackupTestService(t, BackupConfig{})
	clock := now
	s.now = func() time.Time { return clock }
	if s.startingUp() {
		t.Fatal("before Start there is no start-up to wait for")
	}
	s.startedAt = now
	if !s.startingUp() {
		t.Fatal("just started: starting up")
	}
	clock = now.Add(backupStartDelay + backupCheckEvery)
	if s.startingUp() {
		t.Fatal("after the first attempt's chance: no longer starting up")
	}
}

func TestAnOutcomeThatCantBeSavedIsSavedAsAFailure(t *testing.T) {
	s, repo, _ := newBackupTestService(t, BackupConfig{})
	repo.finishFails = 1
	runNow(t, s, 1)
	res := repo.result(t, 1)
	if res.Status != types.BackupStatusFailed || !strings.Contains(res.Error, "couldn't be saved") {
		t.Fatalf("the run must not be left running, got %+v", res)
	}
}

func TestErrorTextIsStoredAsValidUTF8(t *testing.T) {
	s, repo, pg := newBackupTestService(t, BackupConfig{})
	pg.dumpErr = errors.New("pg_dump: erreur : r\xe9seau")
	runNow(t, s, 1)
	if res := repo.result(
		t, 1,
	); !utf8.ValidString(res.Error) ||
		!strings.Contains(res.Error, "r?seau") {
		t.Fatalf("expected the bad byte replaced, got %q", res.Error)
	}
}

func TestAnOlderBackupThatCantBeCopiedDoesNotUndoTodaysCopy(t *testing.T) {
	copyDir := t.TempDir()
	s, repo, _ := newBackupTestService(t, BackupConfig{CopyDir: copyDir, Password: "pw"})
	// An older local backup the copy folder missed, damaged so it can't be read back.
	old := filepath.Join(
		s.cfg.Dir, "pharmacy-"+time.Now().Add(-24*time.Hour).Format("20060102-150405")+".dump",
	)
	if err := os.WriteFile(old, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.runner = &damagedAware{pgFake: &pgFake{version: "pg_dump (PostgreSQL) 18.6\n"}}
	runNow(t, s, 1)
	res := repo.result(t, 1)
	if res.CopyStatus != types.BackupCopied || !strings.Contains(res.CopyError, "older backups") {
		t.Fatalf("expected today's copy kept and the older one noted, got %+v", res)
	}
	w := backupWarning(
		time.Now(), backupState{enabled: true}, &types.BackupRun{Status: "ok"}, &types.BackupRun{
			Status:     "ok",
			StartedAt:  time.Now(),
			CopyStatus: &res.CopyStatus,
			CopyError:  &res.CopyError,
		},
	)
	if w.Level != "warning" || !strings.Contains(w.Message, "older backups") {
		t.Fatalf("expected an amber warning about the older backups, got %+v", w)
	}
}

// damagedAware fails pg_restore on a stream or file that says "damaged".
type damagedAware struct{ *pgFake }

func (d *damagedAware) Run(ctx context.Context, cmd backup.Command) error {
	if toolName(cmd.Path) == "pg_restore" && !slices.Contains(cmd.Args, "--version") {
		var data []byte
		if cmd.Stdin != nil {
			data, _ = io.ReadAll(cmd.Stdin)
		} else {
			data, _ = os.ReadFile(cmd.Args[len(cmd.Args)-1])
		}
		if strings.Contains(string(data), "damaged") {
			return errors.New("pg_restore: error: could not read input file")
		}
		return nil
	}
	return d.pgFake.Run(ctx, cmd)
}

func TestDueForBackup(t *testing.T) {
	started := time.Date(2026, 12, 6, 8, 0, 0, 0, time.Local)
	at := func(h, m int) time.Time { return time.Date(2026, 12, 6, h, m, 0, 0, time.Local) }
	ptr := func(t time.Time) *time.Time { return &t }
	yesterday := time.Date(2026, 12, 5, 17, 0, 0, 0, time.Local)
	never := time.Time{}

	cases := []struct {
		name        string
		now         time.Time
		lastOK      *time.Time
		lastAttempt time.Time
		want        bool
	}{
		{"just started", at(8, 5), nil, never, false},
		{"up ten minutes, never backed up", at(8, 10), nil, never, true},
		{"last good one was yesterday", at(9, 0), &yesterday, never, true},
		{"already one today", at(15, 0), ptr(at(8, 10)), at(8, 10), false},
		{"this server failed 20 minutes ago", at(9, 0), &yesterday, at(8, 40), false},
		{"this server failed an hour ago", at(9, 41), &yesterday, at(8, 40), true},
		// A run cut short by the restart, or stamped by a clock since corrected, is not an
		// attempt by this server: only lastAttempt (kept in memory) holds the retry back.
		{"nothing tried since the restart", at(8, 10), &yesterday, never, true},
		{"the clock was set back after an attempt", at(9, 0), &yesterday,
			time.Date(2027, 1, 6, 9, 0, 0, 0, time.Local), true},
	}
	for _, c := range cases {
		if got := dueForBackup(c.now, started, c.lastOK, c.lastAttempt); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestStartingUpEndsWhenTheFirstAttemptFinishes(t *testing.T) {
	s, _, pg := newBackupTestService(t, BackupConfig{})
	clock := time.Date(2026, 12, 7, 8, 0, 0, 0, time.Local)
	s.now = func() time.Time { return clock }
	s.startedAt = clock
	clock = clock.Add(2 * time.Minute)
	if !s.startingUp() {
		t.Fatal("just started: starting up")
	}
	pg.dumpErr = errors.New("disk full")
	runNow(t, s, 1)
	if s.startingUp() {
		t.Fatal("once a backup has been tried and finished, no more 'starts in a few minutes'")
	}
	if s.lastAttempt != clock {
		t.Fatalf("the attempt should hold the retry back, got %v", s.lastAttempt)
	}
}

func TestTodaysUncopiedBackupStaysRedAfterALaterFailure(t *testing.T) {
	now := time.Date(2026, 12, 6, 9, 30, 0, 0, time.Local)
	morning := &types.BackupRun{
		Status: types.BackupStatusOK, StartedAt: time.Date(2026, 12, 6, 8, 10, 0, 0, time.Local),
		CopyStatus: ptrTo(types.BackupCopyFailed), CopyError: ptrTo("the drive isn't there"),
	}
	later := &types.BackupRun{Status: types.BackupStatusFailed, Error: ptrTo("disk full")}
	w := backupWarning(now, backupState{enabled: true}, later, morning)
	if w.Level != "error" || !strings.Contains(w.Message, "wasn't copied") {
		t.Fatalf("today's only backup is on this computer alone: expected red, got %+v", w)
	}
}

func TestTheClockNoticeWaitsForTheBackupOnItsWay(t *testing.T) {
	now := time.Date(2026, 12, 6, 8, 5, 0, 0, time.Local)
	yesterday := &types.BackupRun{
		Status: types.BackupStatusOK, StartedAt: now.Add(-20 * time.Hour),
		CopyStatus: ptrTo(types.BackupCopied),
	}
	for _, state := range []backupState{
		{enabled: true, ahead: true, startingUp: true},
		{enabled: true, ahead: true, running: true},
	} {
		if w := backupWarning(now, state, yesterday, yesterday); w.Level != "" {
			t.Errorf("%+v: expected nothing while today's backup is on its way, got %+v", state, w)
		}
	}
	failed := &types.BackupRun{Status: types.BackupStatusFailed, Error: ptrTo("pg_dump not found")}
	w := backupWarning(now, backupState{enabled: true, ahead: true}, failed, yesterday)
	if !strings.Contains(w.Message, "pg_dump not found") {
		t.Fatalf("a real failure must not be hidden behind the clock notice, got %+v", w)
	}
}

func TestBackupWarning(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.Local)
	str := func(s string) *string { return &s }
	ok := func(age time.Duration, copyStatus string) *types.BackupRun {
		return &types.BackupRun{
			Status: types.BackupStatusOK, StartedAt: now.Add(-age), CopyStatus: str(copyStatus),
		}
	}
	failed := &types.BackupRun{Status: types.BackupStatusFailed, Error: str("disk full")}

	cases := []struct {
		name          string
		latest, last  *types.BackupRun
		level, phrase string
	}{
		{"all well", ok(time.Hour, "copied"), ok(time.Hour, "copied"), "", ""},
		{"never backed up", nil, nil, "warning", "No backup"},
		{"last run failed", failed, ok(25*time.Hour, "copied"), "error", "disk full"},
		{"two days without one", ok(49*time.Hour, "copied"), ok(49*time.Hour, "copied"),
			"error", "2 days"},
		{"copy failed", ok(time.Hour, "copy_failed"), ok(time.Hour, "copy_failed"), "error",
			"wasn't copied"},
		{"no copy folder", ok(time.Hour, "no_copy_dir"), ok(time.Hour, "no_copy_dir"), "warning",
			"BACKUP_COPY_DIR"},
		{"no password", ok(time.Hour, "no_password"), ok(time.Hour, "no_password"), "warning",
			"BACKUP_PASSWORD"},
	}
	for _, c := range cases {
		w := backupWarning(now, backupState{enabled: true}, c.latest, c.last)
		if w.Level != c.level || !strings.Contains(w.Message, c.phrase) {
			t.Errorf("%s: got %+v", c.name, w)
		}
	}
	if w := backupWarning(now, backupState{}, nil, nil); w.Level != "error" ||
		!strings.Contains(w.Message, "turned off") {
		t.Errorf("disabled backups should be an error, got %+v", w)
	}
}

func TestWarningsWhileTheNextBackupIsOnItsWay(t *testing.T) {
	now := time.Date(2026, 12, 7, 8, 25, 0, 0, time.Local)
	ok := &types.BackupRun{Status: types.BackupStatusOK, StartedAt: now.Add(-62 * time.Hour)}
	interrupted := &types.BackupRun{Status: types.BackupStatusFailed, Error: ptrTo(interruptedRun)}
	other := &types.BackupRun{Status: types.BackupStatusFailed, Error: ptrTo("disk full")}

	cases := []struct {
		name          string
		state         backupState
		latest        *types.BackupRun
		level, phrase string
	}{
		{"overdue while a backup runs", backupState{enabled: true, running: true}, ok,
			"warning", "being made now"},
		{"overdue, nothing on its way", backupState{enabled: true}, ok, "error", "days old"},
		{"cut short, starting up", backupState{enabled: true, startingUp: true}, interrupted,
			"warning", "cut short"},
		{"cut short, nothing on its way", backupState{enabled: true}, interrupted, "error",
			"cut short"},
		{"a failure is amber while the next backup is about to try",
			backupState{enabled: true, startingUp: true}, other, "warning", "disk full"},
		{"a failure is amber while a new backup runs",
			backupState{enabled: true, running: true}, other, "warning", "being made now"},
		{"a failure with nothing on its way is red", backupState{enabled: true}, other, "error",
			"disk full"},
	}
	for _, c := range cases {
		w := backupWarning(now, c.state, c.latest, ok)
		if w.Level != c.level || !strings.Contains(w.Message, c.phrase) {
			t.Errorf("%s: got %+v", c.name, w)
		}
	}
}

func TestAFailureAfterTodaysGoodBackupIsAmber(t *testing.T) {
	now := time.Date(2026, 12, 6, 14, 30, 0, 0, time.Local)
	morning := &types.BackupRun{
		Status: types.BackupStatusOK, StartedAt: time.Date(2026, 12, 6, 8, 10, 0, 0, time.Local),
		CopyStatus: ptrTo(types.BackupCopied),
	}
	cut := &types.BackupRun{Status: types.BackupStatusFailed, Error: ptrTo(interruptedRun)}
	w := backupWarning(now, backupState{enabled: true}, cut, morning)
	if w.Level != "warning" || !strings.Contains(w.Message, "earlier backup is fine") ||
		strings.Contains(w.Message, "starts a few minutes") {
		t.Fatalf("expected amber, saying today's backup is fine, got %+v", w)
	}
}

func TestRunsDatedAheadSayToCheckTheClockUntilTodayIsBackedUp(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.Local)
	yesterday := &types.BackupRun{
		Status: types.BackupStatusOK, StartedAt: now.Add(-20 * time.Hour),
		CopyStatus: ptrTo(types.BackupCopied),
	}
	w := backupWarning(now, backupState{enabled: true, ahead: true}, yesterday, yesterday)
	if w.Level != "error" || !strings.Contains(w.Message, "date and time") {
		t.Fatalf("expected a clock warning, got %+v", w)
	}
	today := &types.BackupRun{
		Status: types.BackupStatusOK, StartedAt: now.Add(-time.Hour),
		CopyStatus: ptrTo(types.BackupCopied),
	}
	if w := backupWarning(
		now, backupState{enabled: true, ahead: true}, today, today,
	); w.Level != "" {
		t.Fatalf("once today is backed up the old dates don't matter, got %+v", w)
	}
}

func TestKeepDaysBelowOneFallsBackToTheDefault(t *testing.T) {
	for _, days := range []int{0, -1} {
		s := NewBackupService(&fakeBackupRepo{}, BackupConfig{KeepDays: days})
		if s.cfg.KeepDays != defaultKeepDays {
			t.Errorf("KeepDays %d: got %d", days, s.cfg.KeepDays)
		}
	}
}

func TestToolCheckForThePanelIsKeptAMinute(t *testing.T) {
	s, _, pg := newBackupTestService(t, BackupConfig{})
	clock := time.Date(2026, 12, 6, 12, 0, 0, 0, time.Local)
	s.now = func() time.Time { return clock }
	counting := &countingRunner{Runner: pg}
	s.runner = counting
	for i := 0; i < 5; i++ {
		if _, err := s.cachedToolCheck(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if counting.n != 2 { // pg_dump --version and pg_restore --version, once
		t.Fatalf("expected one check (2 runs), got %d runs", counting.n)
	}
	clock = clock.Add(time.Minute)
	s.cachedToolCheck(context.Background())
	if counting.n != 4 {
		t.Fatalf("expected a fresh check after a minute, got %d runs", counting.n)
	}
}

type countingRunner struct {
	backup.Runner
	n int
}

func (c *countingRunner) Run(ctx context.Context, cmd backup.Command) error {
	c.n++
	return c.Runner.Run(ctx, cmd)
}

func TestDefaultBackupDirUnderGoRun(t *testing.T) {
	cases := map[string]string{
		"/tmp/go-build123/b001/exe/pharmacy":             "backups",
		"/home/dev/.gotmp/go-build456/b001/exe/pharmacy": "backups",
		`C:\pharmacy\pharmacy.exe`:                       "", // beside the program
		"/opt/pharmacy/pharmacy":                         filepath.Join("/opt/pharmacy", "backups"),
	}
	for exe, want := range cases {
		got := defaultBackupDirFor(exe, "/tmp")
		if want == "" {
			want = filepath.Join(filepath.Dir(exe), "backups")
		}
		if got != want {
			t.Errorf("%s: got %s, want %s", exe, got, want)
		}
	}
}

func ptrTo(s string) *string { return &s }

func TestStopEndsARunningBackupAndRecordsIt(t *testing.T) {
	for _, trigger := range []string{types.BackupTriggerManual, types.BackupTriggerScheduled} {
		t.Run(trigger, func(t *testing.T) {
			s, repo, pg := newBackupTestService(t, BackupConfig{})
			pg.untilCancelled = make(chan struct{})
			scheduled := make(chan error, 1)
			if trigger == types.BackupTriggerManual {
				if _, err := s.RunNow(context.Background(), 1); err != nil {
					t.Fatal(err)
				}
			} else {
				go func() { scheduled <- s.RunScheduled(context.Background()) }()
			}
			<-pg.untilCancelled // pg_dump is running

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.Stop(ctx); err != nil {
				t.Fatal("Stop should wait for the backup to record its end:", err)
			}
			if s.Running() {
				t.Fatal("no backup should be running after Stop")
			}
			res := repo.result(t, 1)
			if res.Status != types.BackupStatusFailed || res.Error != interruptedRun {
				t.Fatalf("expected the run recorded as stopped, got %+v", res)
			}
			if trigger == types.BackupTriggerScheduled {
				if err := <-scheduled; err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.RunNow(context.Background(), 1); err == nil {
				t.Fatal("a stopped service must not start another backup")
			}
		})
	}
}

func TestStopWithNoBackupRunningReturnsAtOnce(t *testing.T) {
	s, _, _ := newBackupTestService(t, BackupConfig{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // nothing to wait for, so even an ended context is fine
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestStopGivesUpWhenItsContextEnds(t *testing.T) {
	s, _, pg := newBackupTestService(t, BackupConfig{})
	pg.block = make(chan struct{}) // a pg_dump that ignores being killed
	if _, err := s.RunNow(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := s.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected Stop to give up, got %v", err)
	}
	close(pg.block)
	waitIdle(s)
}

// At a stop signal the schedule's own context ends first, killing pg_dump, and Stop comes only
// after the requests have drained: the run is still recorded as stopped, not as a raw kill error.
func TestScheduledBackupCutByItsContextIsRecordedAsStopped(t *testing.T) {
	s, repo, pg := newBackupTestService(t, BackupConfig{})
	pg.untilCancelled = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	scheduled := make(chan error, 1)
	go func() { scheduled <- s.RunScheduled(ctx) }()
	<-pg.untilCancelled
	cancel()
	if err := <-scheduled; err != nil {
		t.Fatal(err)
	}
	if res := repo.result(t, 1); res.Status != types.BackupStatusFailed ||
		res.Error != interruptedRun {
		t.Fatalf("expected the run recorded as stopped, got %+v", res)
	}
}

// A stop while today's backup is being copied must not leave it saved as a good backup with a
// failed copy: nothing would retry the copy until tomorrow. It is recorded as stopped, so the
// schedule makes it again after start-up.
func TestStopDuringTheCopyIsRecordedAsStopped(t *testing.T) {
	s, repo, pg := newBackupTestService(t, BackupConfig{CopyDir: t.TempDir(), Password: "pw"})
	pg.copyUntilCancelled = make(chan struct{})
	if _, err := s.RunNow(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	<-pg.copyUntilCancelled
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if res := repo.result(t, 1); res.Status != types.BackupStatusFailed ||
		res.Error != interruptedRun {
		t.Fatalf("expected the run recorded as stopped, got %+v", res)
	}
}

// A step that failed on its own keeps its real error even when a stop arrives before the backup
// has finished: only a step the stop cut off is recorded as stopped.
func TestARealFailureIsKeptWhenAStopFollows(t *testing.T) {
	s, _, _ := newBackupTestService(t, BackupConfig{
		CopyDir: filepath.Join(t.TempDir(), "unplugged"), Password: "pw",
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	res := s.make(ctx) // the copy fails: the drive is unplugged
	cancel()           // and only then the stop
	if res.CopyStatus != types.BackupCopyFailed {
		t.Fatalf("expected the real copy failure, got %+v", res)
	}

	// A hung dump cut by backupTimeout is a real failure too, not a stop.
	_, _, pg := newBackupTestService(t, BackupConfig{})
	pg.untilCancelled = make(chan struct{})
	s.runner = pg
	s.cfg.CopyDir = ""
	hung, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	if res := s.make(hung); res.Error == interruptedRun || res.Status != types.BackupStatusFailed {
		t.Fatalf("a timed-out dump is a failure, not a stop, got %+v", res)
	}
}

// The step the stop cuts off is what makes a run "stopped", decided where it failed.
func TestAStepCutByTheStopIsReportedAsStopped(t *testing.T) {
	s, _, pg := newBackupTestService(t, BackupConfig{})
	pg.untilCancelled = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-pg.untilCancelled; cancel() }()
	if res := s.make(ctx); res.Status != types.BackupStatusFailed || res.Error != interruptedRun {
		t.Fatalf("expected the dump cut by the stop reported as stopped, got %+v", res)
	}
}
