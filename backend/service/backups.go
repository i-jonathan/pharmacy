package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"pharmacy/httperror"
	"pharmacy/internal/backup"
	"pharmacy/internal/types"
	"pharmacy/repository"

	"github.com/jmoiron/sqlx"
)

const (
	backupKeepMin   = 3
	defaultKeepDays = 14
	// A dump that takes longer than this has hung.
	backupTimeout = 30 * time.Minute
	// The schedule waits this long after start-up, and this long after a failed attempt.
	backupStartDelay = 10 * time.Minute
	backupRetryDelay = time.Hour
	backupCheckEvery = 10 * time.Minute
	// No good backup for this long is an error, not just a missed day.
	backupOverdue = 48 * time.Hour
)

// BackupConfig is the backup part of the server's settings.
type BackupConfig struct {
	Enabled  bool
	Dir      string
	CopyDir  string
	Password string
	KeepDays int
	PgBinDir string
	Conn     backup.Conn
}

type backupService struct {
	repo repository.PharmacyRepository
	cfg  BackupConfig

	runner     backup.Runner
	toolEnv    backup.ToolEnv
	now        func() time.Time
	workFactor int

	running sync.Mutex
	busy    bool
	busyMu  sync.Mutex
	// workDone closes when the backup holding running has saved its outcome (guarded by busyMu).
	workDone chan struct{}

	// stopped ends with Stop: the schedule, and any backup being made.
	stopped context.Context
	stop    context.CancelFunc

	// Guarded by busyMu. startedAt is when the schedule started (zero before Start);
	// lastAttempt is when this server last started a backup, and attemptFinished whether one
	// it started has finished. The retry delay and "starting up" go by these, not the stored
	// runs: runs from before a restart, or stamped by a clock since corrected, don't count.
	startedAt       time.Time
	lastAttempt     time.Time
	attemptFinished bool

	toolsMu        sync.Mutex
	toolsCheckedAt time.Time
	toolsLine      string
	toolsErr       error
}

func NewBackupService(repo repository.PharmacyRepository, cfg BackupConfig) *backupService {
	if cfg.KeepDays < 1 {
		log.Printf("backup: BACKUP_KEEP_DAYS=%d is below 1; keeping %d days", cfg.KeepDays,
			defaultKeepDays)
		cfg.KeepDays = defaultKeepDays
	}
	stopped, stop := context.WithCancel(context.Background())
	return &backupService{
		repo:    repo,
		cfg:     cfg,
		runner:  backup.ExecRunner{},
		toolEnv: backup.DefaultToolEnv(),
		now:     time.Now,
		stopped: stopped,
		stop:    stop,
	}
}

// Stop ends the schedule and any backup being made, which is saved as failed (interruptedRun),
// and waits until it is saved or ctx ends. The server calls it as it shuts down; no backup starts
// after it. The schedule's next attempt after start-up makes the missed backup.
func (s *backupService) Stop(ctx context.Context) error {
	s.stop()
	s.busyMu.Lock()
	done := s.workDone
	busy := s.busy
	s.busyMu.Unlock()
	if !busy {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Running tells whether a backup is being made right now.
func (s *backupService) Running() bool {
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	return s.busy
}

// RunNow starts a backup for an admin's "Back up now", audited under userID, and returns its run
// at once, still running: the Backups panel polls until it finishes, so a slow backup never meets
// a proxy's request timeout. Only a request that can't start one is an error; a backup that fails
// is a recorded outcome.
func (s *backupService) RunNow(ctx context.Context, userID int) (types.BackupRun, error) {
	id, err := s.start(ctx, types.BackupTriggerManual, userID)
	if err != nil {
		return types.BackupRun{}, err
	}
	go s.work(context.WithoutCancel(ctx), id)
	run, err := s.repo.FetchBackupRun(ctx, id)
	if err != nil {
		return types.BackupRun{ID: id, Status: types.BackupStatusRunning}, nil
	}
	return run, nil
}

// RunScheduled makes the daily backup, returning when it is done.
func (s *backupService) RunScheduled(ctx context.Context) error {
	id, err := s.start(ctx, types.BackupTriggerScheduled, 0)
	if err != nil {
		return err
	}
	s.work(ctx, id)
	return nil
}

// start takes the one-backup-at-a-time lock and records the run (and, for a manual one, its
// audit entry). On success the caller must call work, which releases the lock.
func (s *backupService) start(ctx context.Context, trigger string, userID int) (int64, error) {
	if !s.running.TryLock() {
		refusal := httperror.Conflict("A backup is already being made. Try again in a minute.", nil)
		refusal.Reason = "backup_running"
		return 0, refusal
	}
	// Checked under busyMu, which Stop takes after stopping: either Stop sees this backup busy
	// and waits for it, or this sees the stop.
	s.busyMu.Lock()
	if s.stopped.Err() != nil {
		s.busyMu.Unlock()
		s.running.Unlock()
		return 0, httperror.NewHttpError(
			http.StatusServiceUnavailable, "The server is shutting down.", nil,
		)
	}
	s.busy = true
	s.workDone = make(chan struct{})
	s.busyMu.Unlock()

	var id int64
	err := runInTx(ctx, s.repo, "failed to start the backup", func(tx *sqlx.Tx) error {
		var err error
		id, err = s.repo.CreateBackupRunTx(ctx, tx, trigger, userID, s.now())
		if err != nil {
			return httperror.ServerError("failed to start the backup", err)
		}
		if trigger == types.BackupTriggerManual {
			return appendAudit(ctx, s.repo, tx, userID, "backup", int(id), "run_requested", "", nil)
		}
		return nil
	})
	if err != nil {
		s.release()
		return 0, err
	}
	s.busyMu.Lock()
	s.lastAttempt = s.now()
	s.busyMu.Unlock()
	return id, nil
}

// work makes the backup recorded as run id, saves how it went and releases the lock.
// Stopped (Stop, or ctx ending), it is saved as failed with interruptedRun.
func (s *backupService) work(ctx context.Context, id int64) {
	defer s.release()

	work, cancel := context.WithTimeout(ctx, backupTimeout)
	defer cancel()
	defer context.AfterFunc(s.stopped, cancel)()
	result := s.make(work)
	// Stopped, by Stop or by the end of the caller's context (the schedule's, at a stop signal);
	// backupTimeout running out is a hung dump, a real failure.
	if s.stopped.Err() != nil || ctx.Err() != nil {
		result = stoppedResult(result)
	}
	if result.Status == types.BackupStatusFailed {
		log.Printf("backup %d failed: %s", id, result.Error)
	}
	// Saved even when ctx has ended (the schedule's, at a stop), so the run doesn't stay running.
	s.finish(context.WithoutCancel(ctx), id, result)
	s.busyMu.Lock()
	s.attemptFinished = true
	s.busyMu.Unlock()
}

// stoppedResult is how a backup the stop cut short is saved. One stopped before it was made, or
// while it was being copied, is saved as stopped (interruptedRun), so the schedule makes it again
// after start-up: a good run with a failed copy would leave today's backup on this computer only
// until tomorrow. A catch-up of older copies cut short is noted as such; the next one retries it.
func stoppedResult(result types.BackupResult) types.BackupResult {
	switch {
	case result.Status == types.BackupStatusFailed,
		result.CopyStatus == types.BackupCopyFailed:
		return types.BackupResult{Status: types.BackupStatusFailed, Error: interruptedRun}
	case result.CopyError != "":
		result.CopyError = "older backups not copied: the server stopped first"
	}
	return result
}

// release ends a backup started by start: no longer busy, Stop's wait is over, and another may
// start.
func (s *backupService) release() {
	s.busyMu.Lock()
	s.busy = false
	close(s.workDone)
	s.busyMu.Unlock()
	s.running.Unlock()
}

// finish saves a run's outcome. Should that fail, it saves a plain failure instead, so the run
// never stays "running" (which would hide the failure from the warnings) until the next restart.
func (s *backupService) finish(ctx context.Context, id int64, result types.BackupResult) {
	// The database refuses text that isn't valid UTF-8.
	clean := func(v string) string { return strings.ToValidUTF8(v, "?") }
	result.Error, result.CopyError = clean(result.Error), clean(result.CopyError)
	err := s.repo.FinishBackupRun(ctx, id, result)
	if err == nil {
		return
	}
	log.Printf("backup %d: saving its outcome: %v", id, err)
	err = s.repo.FinishBackupRun(ctx, id, types.BackupResult{
		Status: types.BackupStatusFailed,
		Error:  clean("The backup's outcome couldn't be saved: " + err.Error()),
	})
	if err != nil {
		log.Printf("backup %d: saving it as failed: %v", id, err)
	}
}

func (s *backupService) maker(tools backup.Tools) *backup.Maker {
	return &backup.Maker{
		Runner:     s.runner,
		Tools:      tools,
		Conn:       s.cfg.Conn,
		Dir:        s.cfg.Dir,
		CopyDir:    s.cfg.CopyDir,
		Password:   s.cfg.Password,
		KeepDays:   s.cfg.KeepDays,
		KeepMin:    backupKeepMin,
		Now:        s.now,
		WorkFactor: s.workFactor,
	}
}

// make does the work of one backup and says how it went.
func (s *backupService) make(ctx context.Context) types.BackupResult {
	failed := func(err error) types.BackupResult {
		return types.BackupResult{Status: types.BackupStatusFailed, Error: err.Error()}
	}
	tools, _, err := s.tools(ctx)
	if err != nil {
		return failed(err)
	}
	m := s.maker(tools)
	name, size, err := m.Dump(ctx)
	if err != nil {
		return failed(err)
	}
	result := types.BackupResult{Status: types.BackupStatusOK, FileName: name, SizeBytes: size}

	switch {
	case s.cfg.CopyDir == "":
		result.CopyStatus = types.BackupNoCopyDir
	case s.cfg.Password == "":
		result.CopyStatus = types.BackupNoPassword
	default:
		if err := m.Copy(ctx, name); err != nil {
			result.CopyStatus = types.BackupCopyFailed
			result.CopyError = err.Error()
			break
		}
		result.CopyStatus = types.BackupCopied
		// Older backups the copy folder missed (the drive was away). One that can't be copied
		// doesn't undo today's copy: it is noted on the run.
		if _, err := m.CatchUp(ctx); err != nil {
			result.CopyError = "older backups not copied: " + err.Error()
		}
		if err := m.Prune(s.cfg.CopyDir, backup.EncryptedSuffix); err != nil {
			log.Printf("backup: pruning %s: %v", s.cfg.CopyDir, err)
		}
	}
	if err := m.Prune(s.cfg.Dir, backup.Suffix); err != nil {
		log.Printf("backup: pruning %s: %v", s.cfg.Dir, err)
	}
	return result
}

// tools picks the first pg_dump/pg_restore found that can back up this server, and returns the
// version line its pg_dump printed. When none can, the error is about the first one found.
func (s *backupService) tools(ctx context.Context) (backup.Tools, string, error) {
	found, err := backup.FindTools(s.cfg.PgBinDir, s.toolEnv)
	if err != nil {
		return backup.Tools{}, "", err
	}
	server, err := s.repo.FetchServerVersionNum(ctx)
	if err != nil {
		return backup.Tools{}, "", fmt.Errorf("can't read the database server's version: %w", err)
	}
	var firstErr error
	firstLine := ""
	for _, tools := range found {
		major, line, err := backup.ToolVersion(ctx, s.runner, tools.PgDump)
		if err == nil {
			err = backup.CheckVersion(major, server)
		}
		// pg_restore reads every backup back: it must read what this pg_dump writes.
		if err == nil {
			var restoreMajor int
			restoreMajor, _, err = backup.ToolVersion(ctx, s.runner, tools.PgRestore)
			if err == nil && restoreMajor < major {
				err = fmt.Errorf("pg_restore %d (%s) can't read backups made by pg_dump %d; "+
					"install the PostgreSQL %d tools together, or set PG_BIN_DIR to them",
					restoreMajor, tools.PgRestore, major, major)
			}
		}
		if err == nil {
			return tools, line, nil
		}
		if firstErr == nil {
			firstErr, firstLine = err, line
		}
	}
	return backup.Tools{}, firstLine, firstErr
}

// Status is what the Backups panel shows.
func (s *backupService) Status(ctx context.Context) (types.BackupStatus, error) {
	runs, err := s.repo.FetchBackupRuns(ctx, 20)
	if err != nil {
		return types.BackupStatus{}, httperror.ServerError("failed to load the backups", err)
	}
	warning, lastOK, err := s.warning(ctx)
	if err != nil {
		return types.BackupStatus{}, err
	}
	status := types.BackupStatus{
		Warning:   warning,
		LastOK:    lastOK,
		Running:   s.Running(),
		Enabled:   s.cfg.Enabled,
		Dir:       s.cfg.Dir,
		CopyDir:   s.cfg.CopyDir,
		Encrypted: s.cfg.CopyDir != "" && s.cfg.Password != "",
		KeepDays:  s.cfg.KeepDays,
		Runs:      runs,
	}
	line, err := s.cachedToolCheck(ctx)
	status.ToolsFound = err == nil
	status.ToolVersion = line
	if err != nil {
		status.ToolError = err.Error()
	}
	return status, nil
}

// cachedToolCheck is the tools check for the panel, kept a minute: the panel reloads every two
// seconds while a backup runs, and each check starts pg_dump and pg_restore once per install.
// A backup itself always checks afresh.
func (s *backupService) cachedToolCheck(ctx context.Context) (string, error) {
	s.toolsMu.Lock()
	defer s.toolsMu.Unlock()
	if !s.toolsCheckedAt.IsZero() && s.now().Sub(s.toolsCheckedAt) < time.Minute {
		return s.toolsLine, s.toolsErr
	}
	// Not the request's context: a closed panel cancelling it must not give a false error.
	check, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	_, line, err := s.tools(check)
	if check.Err() != nil {
		// Slow, not wrong (a virus scan on first launch, say): report it, but check again next
		// time rather than show it for a minute.
		return line, err
	}
	s.toolsLine, s.toolsErr, s.toolsCheckedAt = line, err, s.now()
	return line, err
}

// Warning is the notice the sidebar shows, if any.
func (s *backupService) Warning(ctx context.Context) (types.BackupWarning, error) {
	warning, _, err := s.warning(ctx)
	return warning, err
}

// warning reads what the warning needs, against the server's clock, and returns it with the
// last good backup.
func (s *backupService) warning(
	ctx context.Context,
) (types.BackupWarning, *types.BackupRun, error) {
	failed := func(err error) (types.BackupWarning, *types.BackupRun, error) {
		return types.BackupWarning{}, nil, httperror.ServerError("failed to load the backups", err)
	}
	now := s.now()
	lastOK, err := s.repo.FetchLastOKBackupRun(ctx, now)
	if err != nil {
		return failed(err)
	}
	latest, err := s.repo.FetchLatestFinishedBackupRun(ctx, now)
	if err != nil {
		return failed(err)
	}
	times, err := s.repo.FetchBackupTimes(ctx, now)
	if err != nil {
		return failed(err)
	}
	state := backupState{
		enabled:    s.cfg.Enabled,
		startingUp: s.startingUp(),
		running:    s.Running(),
		ahead:      times.Ahead,
	}
	return backupWarning(now, state, latest, lastOK), lastOK, nil
}

// startingUp is true from Start until the schedule's first attempt has had its chance (plus a
// few minutes to run), or until any backup this server started has finished, whichever is
// first: a shop opening after a long weekend isn't shown an error the first backup of the day
// is about to clear, and no longer than that.
func (s *backupService) startingUp() bool {
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	return !s.startedAt.IsZero() && !s.attemptFinished &&
		s.now().Sub(s.startedAt) < backupStartDelay+backupCheckEvery
}

// backupState is what, besides the runs, decides the warning.
type backupState struct {
	enabled bool
	// startingUp: the schedule's first attempt hasn't had its chance yet.
	startingUp bool
	// running: a backup is being made right now.
	running bool
	// ahead: some runs are dated after now (the clock was ahead, or is now behind).
	ahead bool
}

// interruptedRun is the error of a run the server stopped in the middle of.
const interruptedRun = "The server stopped before this backup finished."

// backupWarning picks the one thing an admin most needs to know about backups: errors before
// warnings. What the next backup, already on its way, is about to fix is only amber.
func backupWarning(
	now time.Time, state backupState, latest, lastOK *types.BackupRun,
) types.BackupWarning {
	warn := func(msg string) types.BackupWarning { return types.BackupWarning{Level: "warning", Message: msg} }
	fail := func(msg string) types.BackupWarning { return types.BackupWarning{Level: "error", Message: msg} }
	// soon is amber while a backup is running or the first one is about to start.
	soon := func(msg string) types.BackupWarning {
		switch {
		case state.running:
			return warn(msg + " A backup is being made now.")
		case state.startingUp:
			return warn(msg + " Today's backup starts a few minutes after the server.")
		}
		return fail(msg)
	}

	if !state.enabled {
		return fail("Automatic backups are turned off (BACKUP_ENABLED).")
	}
	y, m, d := now.Date()
	doneToday := lastOK != nil &&
		!lastOK.StartedAt.Before(time.Date(y, m, d, 0, 0, 0, 0, now.Location()))
	copyFailed := func() (types.BackupWarning, bool) {
		if lastOK == nil || lastOK.CopyStatus == nil ||
			*lastOK.CopyStatus != types.BackupCopyFailed {
			return types.BackupWarning{}, false
		}
		msg := "The last backup wasn't copied."
		if lastOK.CopyError != nil {
			msg = "The last backup wasn't copied: " + *lastOK.CopyError
		}
		return fail(msg), true
	}

	if latest != nil && latest.Status == types.BackupStatusFailed {
		msg := "The last backup failed."
		switch {
		case latest.Error != nil && *latest.Error == interruptedRun:
			msg = "The last backup was cut short when the server stopped."
		case latest.Error != nil:
			msg = "The last backup failed: " + *latest.Error
		}
		if doneToday {
			// Today is backed up already, and the schedule won't try again until tomorrow, so a
			// later failure is amber; unless today's backup is on this computer only.
			if w, ok := copyFailed(); ok {
				return w
			}
			return warn(msg + " Today's earlier backup is fine.")
		}
		return soon(msg)
	}
	// Runs dated after now: the clock was ahead when they were made, or is behind now. Backups
	// carry on either way, so this only matters while today has no good backup and none is on
	// its way.
	if state.ahead && !doneToday && !state.running && !state.startingUp {
		return fail("Some backups are dated after now: check this computer's date and time.")
	}
	if lastOK == nil {
		return warn("No backup has been made yet.")
	}
	if age := now.Sub(lastOK.StartedAt); age > backupOverdue {
		return soon(fmt.Sprintf("The last good backup is %d days old.", int(age.Hours()/24)))
	}
	copyStatus := ""
	if lastOK.CopyStatus != nil {
		copyStatus = *lastOK.CopyStatus
	}
	switch copyStatus {
	case types.BackupCopyFailed:
		w, _ := copyFailed()
		return w
	case types.BackupNoCopyDir:
		return warn("Backups are only on this computer. Set BACKUP_COPY_DIR to copy them to a " +
			"drive or folder of their own.")
	case types.BackupNoPassword:
		return warn("Backups aren't copied: set BACKUP_PASSWORD, which encrypts the copy.")
	case types.BackupCopied:
		if lastOK.CopyError != nil && *lastOK.CopyError != "" {
			return warn("The last backup was copied, but " + *lastOK.CopyError)
		}
	}
	return types.BackupWarning{}
}

// dueForBackup is the schedule: once the server has been up a while, back up when today has no
// good backup yet (lastOK, dated at or before now) and this server's last attempt wasn't within
// the hour. An attempt time after now (the clock has been set back) counts as stale.
func dueForBackup(now, startedAt time.Time, lastOK *time.Time, lastAttempt time.Time) bool {
	if now.Sub(startedAt) < backupStartDelay {
		return false
	}
	y, m, d := now.Date()
	startOfDay := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	if lastOK != nil && !lastOK.Before(startOfDay) && !lastOK.After(now) {
		return false
	}
	if lastAttempt.IsZero() || lastAttempt.After(now) {
		return true
	}
	return now.Sub(lastAttempt) >= backupRetryDelay
}

// Start marks runs the last server left unfinished as failed and, when backups are enabled,
// starts the daily schedule. It returns at once; the schedule stops with ctx.
func (s *backupService) Start(ctx context.Context) {
	if err := s.repo.FailUnfinishedBackupRuns(
		ctx, interruptedRun,
	); err != nil {
		log.Printf("backup: marking unfinished runs: %v", err)
	}
	if !s.cfg.Enabled {
		log.Println("backup: automatic backups are turned off")
		return
	}
	startedAt := s.now()
	s.busyMu.Lock()
	s.startedAt = startedAt
	s.busyMu.Unlock()
	go func() {
		ticker := time.NewTicker(backupCheckEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.stopped.Done():
				return
			case <-ticker.C:
				s.tick(ctx, startedAt)
			}
		}
	}()
}

func (s *backupService) tick(ctx context.Context, startedAt time.Time) {
	now := s.now()
	times, err := s.repo.FetchBackupTimes(ctx, now)
	if err != nil {
		log.Printf("backup: reading the last backup: %v", err)
		return
	}
	s.busyMu.Lock()
	lastAttempt := s.lastAttempt
	s.busyMu.Unlock()
	if !dueForBackup(now, startedAt, times.LastOK, lastAttempt) {
		return
	}
	if err := s.RunScheduled(ctx); err != nil {
		var refusal *httperror.HTTPError
		if !errors.As(err, &refusal) || refusal.Reason != "backup_running" {
			log.Printf("backup: %v", err)
		}
	}
}

// DefaultBackupDir is a "backups" folder beside the server's executable, or in the working
// folder under `go run`, whose executable lives in a temporary go-build folder (under the temp
// folder, or GOTMPDIR) that is deleted.
func DefaultBackupDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "backups"
	}
	return defaultBackupDirFor(exe, os.TempDir())
}

func defaultBackupDirFor(exe, tempDir string) string {
	if strings.HasPrefix(exe, tempDir) || strings.Contains(filepath.ToSlash(exe), "/go-build") {
		return "backups"
	}
	return filepath.Join(filepath.Dir(exe), "backups")
}
