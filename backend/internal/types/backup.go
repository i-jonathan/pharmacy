package types

import "time"

// Backup run triggers and statuses, as stored in backup_run.
const (
	BackupTriggerScheduled = "scheduled"
	BackupTriggerManual    = "manual"

	BackupStatusRunning = "running"
	BackupStatusOK      = "ok"
	BackupStatusFailed  = "failed"

	// What happened to the encrypted copy of a backup.
	BackupCopied     = "copied"
	BackupNoCopyDir  = "no_copy_dir"
	BackupNoPassword = "no_password"
	BackupCopyFailed = "copy_failed"
)

// BackupRun is one backup attempt.
type BackupRun struct {
	ID          int64      `json:"id"           db:"id"`
	Trigger     string     `json:"trigger"      db:"trigger"`
	RequestedBy *string    `json:"requested_by" db:"requested_by"`
	StartedAt   time.Time  `json:"started_at"   db:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"  db:"finished_at"`
	Status      string     `json:"status"       db:"status"`
	FileName    *string    `json:"file_name"    db:"file_name"`
	SizeBytes   *int64     `json:"size_bytes"   db:"size_bytes"`
	CopyStatus  *string    `json:"copy_status"  db:"copy_status"`
	CopyError   *string    `json:"copy_error"   db:"copy_error"`
	Error       *string    `json:"error"        db:"error"`
}

// BackupResult is how a run ended, written back to its row.
type BackupResult struct {
	Status     string
	FileName   string
	SizeBytes  int64
	CopyStatus string
	CopyError  string
	Error      string
}

// BackupTimes are the moments the schedule decides on.
// BackupTimes are what the schedule reads from the runs, against the server's clock. Runs dated
// after now (the clock was ahead when they were made) are left out of LastOK, so a corrected
// clock doesn't stop backups; Ahead says there are such runs.
type BackupTimes struct {
	LastOK *time.Time `db:"last_ok"`
	Ahead  bool       `db:"ahead"`
}

// BackupWarning is the one notice the Backups panel and the sidebar show, if any.
type BackupWarning struct {
	// Level is "" (all is well), "warning" (amber) or "error" (red).
	Level   string `json:"level"`
	Message string `json:"message"`
}

// BackupStatus is what the Backups panel shows.
type BackupStatus struct {
	Warning     BackupWarning `json:"warning"`
	LastOK      *BackupRun    `json:"last_ok"`
	Running     bool          `json:"running"`
	Enabled     bool          `json:"enabled"`
	Dir         string        `json:"dir"`
	CopyDir     string        `json:"copy_dir"`
	Encrypted   bool          `json:"encrypted"`
	KeepDays    int           `json:"keep_days"`
	ToolsFound  bool          `json:"tools_found"`
	ToolVersion string        `json:"tool_version"`
	ToolError   string        `json:"tool_error"`
	Runs        []BackupRun   `json:"runs"`
}
