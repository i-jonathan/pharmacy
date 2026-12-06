package service

import (
	"context"
	"errors"
	"fmt"
	"log"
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

	// startedAt is when the schedule started; zero before Start.
	startedAt time.Time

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
	return &backupService{
		repo:    repo,
		cfg:     cfg,
		runner:  backup.ExecRunner{},
		toolEnv: backup.DefaultToolEnv(),
		now:     time.Now,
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
	s.setBusy(true)

	var id int64
	err := runInTx(ctx, s.repo, "failed to start the backup", func(tx *sqlx.Tx) error {
		var err error
		id, err = s.repo.CreateBackupRunTx(ctx, tx, trigger, userID)
		if err != nil {
			return httperror.ServerError("failed to start the backup", err)
		}
		if trigger == types.BackupTriggerManual {
			return appendAudit(ctx, s.repo, tx, userID, "backup", int(id), "run_requested", "", nil)
		}
		return nil
	})
	if err != nil {
		s.setBusy(false)
		s.running.Unlock()
		return 0, err
	}
	return id, nil
}

// work makes the backup recorded as run id, saves how it went and releases the lock.
func (s *backupService) work(ctx context.Context, id int64) {
	defer s.running.Unlock()
	defer s.setBusy(false)

	work, cancel := context.WithTimeout(ctx, backupTimeout)
	defer cancel()
	result := s.make(work)
	if result.Status == types.BackupStatusFailed {
		log.Printf("backup %d failed: %s", id, result.Error)
	}
	s.finish(ctx, id, result)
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

func (s *backupService) setBusy(busy bool) {
	s.busyMu.Lock()
	s.busy = busy
	s.busyMu.Unlock()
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
	lastOK, err := s.repo.FetchLastOKBackupRun(ctx)
	if err != nil {
		return types.BackupStatus{}, httperror.ServerError("failed to load the backups", err)
	}
	status := types.BackupStatus{
		Warning:   backupWarning(s.now(), s.state(), latestFinished(runs), lastOK),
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
	_, s.toolsLine, s.toolsErr = s.tools(ctx)
	s.toolsCheckedAt = s.now()
	return s.toolsLine, s.toolsErr
}

// Warning is the notice the sidebar shows, if any.
func (s *backupService) Warning(ctx context.Context) (types.BackupWarning, error) {
	runs, err := s.repo.FetchBackupRuns(ctx, 5)
	if err != nil {
		return types.BackupWarning{}, httperror.ServerError("failed to load the backups", err)
	}
	lastOK, err := s.repo.FetchLastOKBackupRun(ctx)
	if err != nil {
		return types.BackupWarning{}, httperror.ServerError("failed to load the backups", err)
	}
	return backupWarning(s.now(), s.state(), latestFinished(runs), lastOK), nil
}

func (s *backupService) state() backupState {
	return backupState{enabled: s.cfg.Enabled, startingUp: s.startingUp(), running: s.Running()}
}

// startingUp is true until the schedule's first attempt has had its chance (plus a few minutes
// to run), so a shop opening after a long weekend isn't shown an error the first backup of the
// day is about to clear.
func (s *backupService) startingUp() bool {
	s.busyMu.Lock()
	startedAt := s.startedAt
	s.busyMu.Unlock()
	return !startedAt.IsZero() && s.now().Sub(startedAt) < backupStartDelay+backupCheckEvery
}

func latestFinished(runs []types.BackupRun) *types.BackupRun {
	for i := range runs {
		if runs[i].Status != types.BackupStatusRunning {
			return &runs[i]
		}
	}
	return nil
}

// backupWarning picks the one thing an admin most needs to know about backups: errors before
// backupState is what, besides the runs, decides the warning.
type backupState struct {
	enabled bool
	// startingUp: the schedule's first attempt hasn't had its chance yet.
	startingUp bool
	// running: a backup is being made right now.
	running bool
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
	if latest != nil && latest.Status == types.BackupStatusFailed {
		if latest.Error == nil {
			return fail("The last backup failed.")
		}
		if *latest.Error == interruptedRun {
			return soon("The last backup was cut short when the server stopped.")
		}
		return fail("The last backup failed: " + *latest.Error)
	}
	if lastOK == nil {
		return warn("No backup has been made yet.")
	}
	// A backup dated well ahead means the computer's clock was wrong then, or is now: the
	// schedule treats it as stale, and the admin should check the clock.
	if lastOK.StartedAt.After(now.Add(time.Hour)) {
		return fail("The last backup is dated " + lastOK.StartedAt.Format("2 Jan 2006 15:04") +
			", after now: check this computer's date and time.")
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
		msg := "The last backup wasn't copied."
		if lastOK.CopyError != nil {
			msg = "The last backup wasn't copied: " + *lastOK.CopyError
		}
		return fail(msg)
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
// good backup yet and the last attempt wasn't within the hour. Times after now (the clock was
// ahead, or has been set back) count as stale, so a wrong clock can't stop backups.
func dueForBackup(now, startedAt time.Time, times types.BackupTimes) bool {
	if now.Sub(startedAt) < backupStartDelay {
		return false
	}
	y, m, d := now.Date()
	startOfDay := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	if times.LastOK != nil && !times.LastOK.Before(startOfDay) && !times.LastOK.After(now) {
		return false
	}
	if times.LastAttempt == nil || times.LastAttempt.After(now) {
		return true
	}
	return now.Sub(*times.LastAttempt) >= backupRetryDelay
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
			case <-ticker.C:
				s.tick(ctx, startedAt)
			}
		}
	}()
}

func (s *backupService) tick(ctx context.Context, startedAt time.Time) {
	times, err := s.repo.FetchBackupTimes(ctx)
	if err != nil {
		log.Printf("backup: reading the last backup: %v", err)
		return
	}
	if !dueForBackup(s.now(), startedAt, times) {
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
