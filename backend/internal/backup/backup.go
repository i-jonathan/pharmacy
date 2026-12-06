// Package backup makes the shop's database backups: a compressed pg_dump in the backup folder,
// checked by reading it back, and an age-encrypted copy in a second folder (an external drive or
// a synced folder), checked the same way. It knows nothing of the database rows that record each
// run; the backup service keeps those.
package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"filippo.io/age"
)

const (
	// Suffix is a plain backup's file extension; EncryptedSuffix the encrypted copy's.
	Suffix          = ".dump"
	EncryptedSuffix = ".dump.age"
	partial         = ".partial"
	nameLayout      = "20060102-150405"
)

// A backup's name is pharmacy-<date>-<time><suffix>; nothing else in a folder is ever touched.
var namePattern = regexp.MustCompile(`^pharmacy-(\d{8}-\d{6})(\.dump(?:\.age)?)(\.partial)?$`)

// Conn is how pg_dump reaches the database.
type Conn struct {
	Host     string
	Port     string
	User     string
	Password string
	Name     string
}

// Maker makes, copies and prunes backups.
type Maker struct {
	Runner   Runner
	Tools    Tools
	Conn     Conn
	Dir      string
	CopyDir  string
	Password string
	KeepDays int
	// KeepMin backups are always kept, however old, so failing backups never empty a folder.
	KeepMin int
	Now     func() time.Time
	// WorkFactor is the scrypt cost (log2) for encrypting copies; 0 keeps age's default. Tests
	// lower it.
	WorkFactor int
}

// Dump writes a new backup to Dir and checks it can be read back. It returns the file's name and
// size. A failed or unreadable dump leaves nothing behind.
func (m *Maker) Dump(ctx context.Context) (string, int64, error) {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return "", 0, fmt.Errorf("can't create the backup folder %s: %w", m.Dir, err)
	}
	name := "pharmacy-" + m.Now().Format(nameLayout) + Suffix
	final := filepath.Join(m.Dir, name)
	temp := final + partial
	defer os.Remove(temp)
	// Create the file owner-only before pg_dump writes to it (pg_dump keeps the mode of a file
	// that exists), so the health data in it is never readable by others, even half-written.
	if f, err := os.OpenFile(temp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err != nil {
		return "", 0, err
	} else if err := f.Close(); err != nil {
		return "", 0, err
	}

	err := m.Runner.Run(ctx, Command{
		Path: m.Tools.PgDump,
		Args: []string{
			"-Fc", "--no-password", "-f", temp,
			// The run making this backup is in it as "running"; restored, the server would
			// mark it failed. A restored database starts with no backup history instead.
			"--exclude-table-data=backup_run",
			"--host", m.Conn.Host, "--port", m.Conn.Port,
			"--username", m.Conn.User, "--dbname", m.Conn.Name,
		},
		Env: []string{"PGPASSWORD=" + m.Conn.Password},
	})
	if err != nil {
		return "", 0, err
	}
	if err := m.readBack(ctx, temp, nil); err != nil {
		return "", 0, fmt.Errorf("the backup could not be read back: %w", err)
	}
	// pg_dump creates the file readable by everyone; it holds customers' health data.
	if err := os.Chmod(temp, 0o600); err != nil {
		return "", 0, err
	}
	if err := syncFile(temp); err != nil {
		return "", 0, err
	}
	if err := os.Rename(temp, final); err != nil {
		return "", 0, err
	}
	info, err := os.Stat(final)
	if err != nil {
		return "", 0, err
	}
	return name, info.Size(), nil
}

// Copy writes an encrypted copy of the backup name to CopyDir and checks it decrypts to a
// readable backup. The folder must already exist: when it doesn't, the drive is most likely
// unplugged, and creating it would fill the machine's own disk instead.
func (m *Maker) Copy(ctx context.Context, name string) error {
	if info, err := os.Stat(m.CopyDir); err != nil || !info.IsDir() {
		return fmt.Errorf("the copy folder %s isn't there (is the drive plugged in?)", m.CopyDir)
	}
	src, err := os.Open(filepath.Join(m.Dir, name))
	if err != nil {
		return err
	}
	defer src.Close()

	final := filepath.Join(m.CopyDir, strings.TrimSuffix(name, Suffix)+EncryptedSuffix)
	temp := final + partial
	defer os.Remove(temp)
	if err := m.writeEncrypted(temp, src); err != nil {
		return err
	}
	if err := m.checkEncrypted(ctx, temp); err != nil {
		return fmt.Errorf("the copy could not be read back: %w", err)
	}
	return os.Rename(temp, final)
}

// writeEncrypted writes and flushes the encrypted copy, so a drive pulled out right after holds
// the whole file, not what was still in the computer's write cache.
func (m *Maker) writeEncrypted(path string, src io.Reader) error {
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := encrypt(dst, src, m.Password, m.WorkFactor); err != nil {
		dst.Close()
		return err
	}
	if err := dst.Sync(); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}

// checkEncrypted decrypts the whole copy into a full read by pg_restore, so every encrypted chunk
// is authenticated and every table's data is read: a damaged copy fails here, not on the day it
// is needed.
func (m *Maker) checkEncrypted(ctx context.Context, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	pr, pw := io.Pipe()
	decrypted := make(chan error, 1)
	go func() {
		err := Decrypt(pw, f, m.Password)
		pw.CloseWithError(err)
		decrypted <- err
	}()
	err = m.readBack(ctx, "", pr)
	pr.CloseWithError(errCheckDone)
	// A decrypting error (a damaged chunk, the wrong password) explains a failed read best;
	// errCheckDone only means pg_restore stopped reading first.
	if decryptErr := <-decrypted; decryptErr != nil && !errors.Is(decryptErr, errCheckDone) {
		return decryptErr
	}
	return err
}

var errCheckDone = errors.New("check finished")

// readBack has pg_restore read the whole backup, from path or else from stdin, writing the SQL
// it would run to nowhere. Unlike --list, which reads only the table of contents, this decodes
// every table's data, so a truncated or damaged backup fails.
func (m *Maker) readBack(ctx context.Context, path string, stdin io.Reader) error {
	args := []string{"--file", os.DevNull}
	if path != "" {
		args = append(args, path)
	}
	return m.Runner.Run(ctx, Command{Path: m.Tools.PgRestore, Args: args, Stdin: stdin})
}

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// CatchUp copies every backup in Dir within the keep window that CopyDir doesn't have yet, so a
// drive that was unplugged catches up. A backup that can't be copied doesn't stop the others:
// it returns how many it copied and every failure, joined.
func (m *Maker) CatchUp(ctx context.Context) (int, error) {
	local, err := m.backups(m.Dir, Suffix)
	if err != nil {
		return 0, err
	}
	copies, err := m.backups(m.CopyDir, EncryptedSuffix)
	if err != nil {
		return 0, err
	}
	have := map[string]bool{}
	for _, c := range copies {
		have[c.stamp] = true
	}
	cutoff := m.cutoff()
	copied := 0
	var errs []error
	for _, b := range local {
		if have[b.stamp] || b.taken.Before(cutoff) {
			continue
		}
		if err := m.Copy(ctx, b.name); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", b.name, err))
			continue
		}
		copied++
	}
	return copied, errors.Join(errs...)
}

// Prune deletes backups with the given suffix in dir that are older than KeepDays, except the
// KeepMin newest, and half-written files left from a day or more ago. Files that aren't
// backups are never touched.
func (m *Maker) Prune(dir, suffix string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	cutoff := m.cutoff()
	var done []backupFile
	var errs []error
	for _, e := range entries {
		b, ok := parseName(e.Name())
		if !ok || b.suffix != suffix {
			continue
		}
		if b.partial {
			if b.taken.Before(m.Now().Add(-24 * time.Hour)) {
				errs = append(errs, os.Remove(filepath.Join(dir, b.name)))
			}
			continue
		}
		done = append(done, b)
	}
	sort.Slice(done, func(i, j int) bool { return done[i].taken.After(done[j].taken) })
	for i, b := range done {
		if i < m.KeepMin || !b.taken.Before(cutoff) {
			continue
		}
		errs = append(errs, os.Remove(filepath.Join(dir, b.name)))
	}
	return errors.Join(errs...)
}

func (m *Maker) cutoff() time.Time {
	return m.Now().AddDate(0, 0, -m.KeepDays)
}

type backupFile struct {
	name    string
	stamp   string
	suffix  string
	partial bool
	taken   time.Time
}

func parseName(name string) (backupFile, bool) {
	match := namePattern.FindStringSubmatch(name)
	if match == nil {
		return backupFile{}, false
	}
	taken, err := time.ParseInLocation(nameLayout, match[1], time.Local)
	if err != nil {
		return backupFile{}, false
	}
	return backupFile{
		name: name, stamp: match[1], suffix: match[2], partial: match[3] != "", taken: taken,
	}, true
}

// backups lists the finished backups with the given suffix in dir, oldest first.
func (m *Maker) backups(dir, suffix string) ([]backupFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []backupFile
	for _, e := range entries {
		if b, ok := parseName(e.Name()); ok && !b.partial && b.suffix == suffix {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].taken.Before(out[j].taken) })
	return out, nil
}

// Encrypt writes src to dst encrypted with age in password mode, the same format as
// `age --passphrase`, so `age -d` decrypts it too.
func Encrypt(dst io.Writer, src io.Reader, password string) error {
	return encrypt(dst, src, password, 0)
}

func encrypt(dst io.Writer, src io.Reader, password string, workFactor int) error {
	recipient, err := age.NewScryptRecipient(password)
	if err != nil {
		return err
	}
	if workFactor > 0 {
		recipient.SetWorkFactor(workFactor)
	}
	w, err := age.Encrypt(dst, recipient)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, src); err != nil {
		return err
	}
	return w.Close()
}

// ErrWrongPassword is returned by Decrypt when the password doesn't open the file.
var ErrWrongPassword = errors.New("wrong password, or not an encrypted backup made with one")

// Decrypt writes the decrypted content of an age file made with a password to dst.
func Decrypt(dst io.Writer, src io.Reader, password string) error {
	identity, err := age.NewScryptIdentity(password)
	if err != nil {
		return err
	}
	r, err := age.Decrypt(src, identity)
	var noMatch *age.NoIdentityMatchError
	if errors.As(err, &noMatch) {
		return ErrWrongPassword
	}
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, r)
	return err
}
