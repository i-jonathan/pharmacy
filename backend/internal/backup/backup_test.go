package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeRunner plays pg_dump and pg_restore: pg_dump writes dumpContent to its -f file, pg_restore
// --list reads its file or stdin and fails unless it starts with dumpContent's prefix.
type fakeRunner struct {
	dumpErr    error
	restoreErr error
	calls      []Command
	listed     [][]byte
}

const dumpContent = "PGDMP fake custom-format dump"

func (f *fakeRunner) Run(_ context.Context, cmd Command) error {
	f.calls = append(f.calls, cmd)
	switch filepath.Base(cmd.Path) {
	case "pg_dump":
		if f.dumpErr != nil {
			return f.dumpErr
		}
		out := cmd.Args[slices.Index(cmd.Args, "-f")+1]
		// The file must already exist, owner-only, before pg_dump writes health data to it.
		if info, err := os.Stat(out); err != nil || info.Mode().Perm() != 0o600 {
			return fmt.Errorf("%s should exist with mode 0600 before pg_dump runs: %v", out, err)
		}
		return os.WriteFile(out, []byte(dumpContent), 0o600)
	case "pg_restore":
		if f.restoreErr != nil {
			return f.restoreErr
		}
		var data []byte
		var err error
		if cmd.Stdin != nil {
			data, err = io.ReadAll(cmd.Stdin)
		} else {
			data, err = os.ReadFile(cmd.Args[len(cmd.Args)-1])
		}
		if err != nil {
			return err
		}
		f.listed = append(f.listed, data)
		if !bytes.HasPrefix(data, []byte("PGDMP")) {
			return errors.New("pg_restore: error: input file does not appear to be a valid archive")
		}
		return nil
	}
	return errors.New("unexpected command " + cmd.Path)
}

var noon = time.Date(2026, 12, 6, 12, 0, 0, 0, time.Local)

func newMaker(t *testing.T, r Runner) *Maker {
	t.Helper()
	return &Maker{
		Runner: r,
		Tools:  Tools{PgDump: "/pg/bin/pg_dump", PgRestore: "/pg/bin/pg_restore"},
		Conn: Conn{
			Host:     "localhost",
			Port:     "5432",
			User:     "app",
			Password: "secret",
			Name:     "shop",
		},
		Dir:      t.TempDir(),
		CopyDir:  t.TempDir(),
		Password: "correct horse battery staple",
		KeepDays: 14,
		KeepMin:  3,
		Now:      func() time.Time { return noon },
		// Keep scrypt fast in tests.
		WorkFactor: 10,
	}
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestDumpWritesACheckedBackup(t *testing.T) {
	r := &fakeRunner{}
	m := newMaker(t, r)

	name, size, err := m.Dump(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if name != "pharmacy-20261206-120000.dump" || size != int64(len(dumpContent)) {
		t.Fatalf("got %s (%d bytes)", name, size)
	}
	if got := files(t, m.Dir); !slices.Equal(got, []string{name}) {
		t.Fatalf("only the finished backup should be left, got %v", got)
	}

	dump := r.calls[0]
	if !slices.Contains(dump.Args, "--exclude-table-data=backup_run") {
		t.Fatalf("the backup history must not be in the backup (it holds this run as running)")
	}
	if !slices.Contains(dump.Args, "-Fc") || !slices.Contains(dump.Args, "--no-password") {
		t.Fatalf(
			"pg_dump should write the compressed custom format without prompting: %v", dump.Args,
		)
	}
	// The password goes to the child through its environment, never on the command line.
	if !slices.Contains(dump.Env, "PGPASSWORD=secret") {
		t.Fatalf("pg_dump should get the password in PGPASSWORD")
	}
	for _, a := range dump.Args {
		if strings.Contains(a, "secret") {
			t.Fatalf("the password must not be on the command line: %v", dump.Args)
		}
	}
	// A full read, not --list (which reads only the table of contents).
	if r.calls[1].Path != "/pg/bin/pg_restore" || r.calls[1].Args[0] != "--file" {
		t.Fatalf("the dump should be read back whole by pg_restore, got %v", r.calls[1])
	}
}

func TestDumpFailureLeavesNoBackup(t *testing.T) {
	r := &fakeRunner{dumpErr: errors.New("pg_dump: error: connection refused")}
	m := newMaker(t, r)
	if _, _, err := m.Dump(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("expected the pg_dump error, got %v", err)
	}
	if got := files(t, m.Dir); len(got) != 0 {
		t.Fatalf("a failed dump must leave nothing behind, got %v", got)
	}
}

func TestUnreadableDumpIsNotKept(t *testing.T) {
	r := &fakeRunner{restoreErr: errors.New("pg_restore: error: unexpected end of file")}
	m := newMaker(t, r)
	if _, _, err := m.Dump(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "unexpected end of file") {
		t.Fatalf("expected the check's error, got %v", err)
	}
	if got := files(t, m.Dir); len(got) != 0 {
		t.Fatalf("a backup that can't be read back must not be kept, got %v", got)
	}
}

func TestCopyIsEncryptedAndChecked(t *testing.T) {
	r := &fakeRunner{}
	m := newMaker(t, r)
	name, _, err := m.Dump(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if err := m.Copy(context.Background(), name); err != nil {
		t.Fatal(err)
	}
	if got := files(t, m.CopyDir); !slices.Equal(got, []string{name + ".age"}) {
		t.Fatalf("expected only the encrypted copy, got %v", got)
	}
	encrypted, err := os.ReadFile(filepath.Join(m.CopyDir, name+".age"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encrypted, []byte(dumpContent)) {
		t.Fatal("the copy must not contain the backup in the clear")
	}
	// The check decrypted it and handed pg_restore the original.
	if last := r.listed[len(r.listed)-1]; string(last) != dumpContent {
		t.Fatalf("pg_restore should have read the decrypted dump, got %q", last)
	}

	var plain bytes.Buffer
	if err := Decrypt(&plain, bytes.NewReader(encrypted), m.Password); err != nil {
		t.Fatal(err)
	}
	if plain.String() != dumpContent {
		t.Fatalf("decrypting should give the backup back, got %q", plain.String())
	}
	if err := Decrypt(
		io.Discard, bytes.NewReader(encrypted), "wrong",
	); !errors.Is(
		err, ErrWrongPassword,
	) {
		t.Fatal("the wrong password must not decrypt it")
	}
}

func TestCopyToMissingFolderFailsWithoutLeftovers(t *testing.T) {
	m := newMaker(t, &fakeRunner{})
	name, _, err := m.Dump(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m.CopyDir = filepath.Join(m.CopyDir, "unplugged-drive")
	if err := m.Copy(context.Background(), name); err == nil {
		t.Fatal("copying to a folder that isn't there should fail")
	}
	if _, err := os.Stat(m.CopyDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the copy folder must not be created: it is the drive that isn't plugged in")
	}
}

func TestCatchUpCopiesWhatTheCopyFolderMisses(t *testing.T) {
	m := newMaker(t, &fakeRunner{})
	write := func(dir, name string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(dumpContent), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(m.Dir, "pharmacy-20261204-120000.dump")
	write(m.Dir, "pharmacy-20261205-120000.dump")
	write(m.CopyDir, "pharmacy-20261205-120000.dump.age")
	write(m.Dir, "pharmacy-20261101-120000.dump") // past the keep window: not copied
	write(m.Dir, "notes.txt")
	// A damaged older backup must not stop the newer ones being copied.
	if err := os.WriteFile(filepath.Join(m.Dir, "pharmacy-20261203-120000.dump"),
		[]byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}

	copied, err := m.CatchUp(context.Background())
	if err == nil || !strings.Contains(err.Error(), "pharmacy-20261203-120000.dump") {
		t.Fatalf("expected the damaged backup named in the error, got %v", err)
	}
	if copied != 1 {
		t.Fatalf("expected one backup copied, got %d", copied)
	}
	want := []string{"pharmacy-20261204-120000.dump.age", "pharmacy-20261205-120000.dump.age"}
	if got := files(t, m.CopyDir); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPruneKeepsTheWindowAndTheNewestFew(t *testing.T) {
	m := newMaker(t, &fakeRunner{})
	names := []string{
		"pharmacy-20261001-120000.dump", // old
		"pharmacy-20261002-120000.dump", // old
		"pharmacy-20261003-120000.dump", // old, but one of the 3 newest
		"pharmacy-20261004-120000.dump", // old, but one of the 3 newest
		"pharmacy-20261201-120000.dump", // within 14 days
		"pharmacy-20261001-120000.dump.partial",
		"pharmacy-20261206-115900.dump.partial", // maybe still being written: kept
		"customer-list.dump",                    // not ours
		"pharmacy-old.dump",                     // not ours
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(m.Dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := m.Prune(m.Dir, ".dump"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"customer-list.dump",
		"pharmacy-20261003-120000.dump",
		"pharmacy-20261004-120000.dump",
		"pharmacy-20261201-120000.dump",
		"pharmacy-20261206-115900.dump.partial",
		"pharmacy-old.dump",
	}
	if got := files(t, m.Dir); !slices.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

func TestPruneWhenBackupsHaveBeenFailingForWeeks(t *testing.T) {
	m := newMaker(t, &fakeRunner{})
	for _, n := range []string{
		"pharmacy-20260901-120000.dump.age",
		"pharmacy-20260902-120000.dump.age",
	} {
		if err := os.WriteFile(filepath.Join(m.CopyDir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Prune(m.CopyDir, ".dump.age"); err != nil {
		t.Fatal(err)
	}
	if got := files(t, m.CopyDir); len(got) != 2 {
		t.Fatalf("the last backups there are must never be deleted, got %v", got)
	}
}
