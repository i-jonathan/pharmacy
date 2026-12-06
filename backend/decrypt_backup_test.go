package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pharmacy/internal/backup"
)

func encryptedBackup(t *testing.T, content, password string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pharmacy-20261206-120000.dump.age")
	var buf bytes.Buffer
	if err := backup.Encrypt(&buf, strings.NewReader(content), password); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func fixedPassword(p string) func() (string, error) {
	return func() (string, error) { return p, nil }
}

func TestDecryptBackupToAFile(t *testing.T) {
	in := encryptedBackup(t, "PGDMP backup", "pw")
	out := filepath.Join(t.TempDir(), "restored.dump")
	var stdout, stderr bytes.Buffer

	code := decryptBackup([]string{"-o", out, in}, &stdout, false, &stderr, fixedPassword("pw"))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	got, err := os.ReadFile(out)
	if err != nil || string(got) != "PGDMP backup" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestDecryptBackupToAPipe(t *testing.T) {
	in := encryptedBackup(t, "PGDMP backup", "pw")
	var stdout, stderr bytes.Buffer
	if code := decryptBackup(
		[]string{in}, &stdout, false, &stderr, fixedPassword("pw"),
	); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if stdout.String() != "PGDMP backup" {
		t.Fatalf("got %q", stdout.String())
	}
}

func TestDecryptBackupRefusesToPrintToTheScreen(t *testing.T) {
	in := encryptedBackup(t, "PGDMP backup", "pw")
	var stdout, stderr bytes.Buffer
	if code := decryptBackup([]string{in}, &stdout, true, &stderr, fixedPassword("pw")); code == 0 {
		t.Fatal("expected a refusal")
	}
	if stdout.Len() != 0 || !strings.Contains(stderr.String(), "-o") {
		t.Fatalf("expected advice to use -o, got %q", stderr.String())
	}
}

func TestDecryptBackupWithTheWrongPassword(t *testing.T) {
	in := encryptedBackup(t, "PGDMP backup", "pw")
	out := filepath.Join(t.TempDir(), "restored.dump")
	var stdout, stderr bytes.Buffer
	code := decryptBackup([]string{"-o", out, in}, &stdout, false, &stderr, fixedPassword("no"))
	if code == 0 || !strings.Contains(stderr.String(), "wrong password") {
		t.Fatalf("expected a wrong-password error, got %d %q", code, stderr.String())
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a failed decrypt must not leave an output file")
	}
}

func TestDecryptBackupNeedsAFile(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := decryptBackup(nil, &stdout, false, &stderr, fixedPassword("pw")); code != 2 {
		t.Fatalf("expected usage error 2, got %d", code)
	}
}

func TestDecryptBackupAsksWhenTheBuiltInPasswordDoesNotOpenIt(t *testing.T) {
	in := encryptedBackup(t, "PGDMP backup", "old password")
	out := filepath.Join(t.TempDir(), "restored.dump")
	var stdout, stderr bytes.Buffer
	asked := false
	ask := func() (string, error) {
		asked = true
		return "old password", nil
	}
	code := decryptBackup([]string{"-o", out, in}, &stdout, false, &stderr,
		fixedPassword("new password"), ask)
	if code != 0 || !asked {
		t.Fatalf(
			"expected it to ask and succeed, got %d (asked %v): %s", code, asked, stderr.String(),
		)
	}
	if got, _ := os.ReadFile(out); string(got) != "PGDMP backup" {
		t.Fatalf("got %q", got)
	}
	if !strings.Contains(stderr.String(), "before the password changed") {
		t.Fatalf("expected a note on why it asks, got %q", stderr.String())
	}
}
