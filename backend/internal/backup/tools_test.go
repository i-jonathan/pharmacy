package backup

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
	"unicode/utf8"
)

func fakeEnv(goos string, onPath map[string]string, globbed []string, existing ...string) ToolEnv {
	exists := map[string]bool{}
	for _, e := range existing {
		exists[e] = true
	}
	return ToolEnv{
		GOOS: goos,
		LookPath: func(name string) (string, error) {
			if p, ok := onPath[name]; ok {
				return p, nil
			}
			return "", exec.ErrNotFound
		},
		Glob: func(string) ([]string, error) { return globbed, nil },
		Exists: func(path string) bool {
			return exists[path]
		},
	}
}

func TestFindToolsInTheConfiguredFolder(t *testing.T) {
	env := fakeEnv("windows", nil, nil,
		`D:\pg\bin\pg_dump.exe`, `D:\pg\bin\pg_restore.exe`)
	found, err := FindTools(`D:\pg\bin`, env)
	if err != nil {
		t.Fatal(err)
	}
	want := Tools{PgDump: `D:\pg\bin\pg_dump.exe`, PgRestore: `D:\pg\bin\pg_restore.exe`}
	if len(found) != 1 || found[0] != want {
		t.Fatalf("only the configured folder should be used, got %+v", found)
	}
}

func TestConfiguredFolderWithoutTheToolsIsAnError(t *testing.T) {
	_, err := FindTools(`D:\pg\bin`, fakeEnv("windows", nil, nil))
	if err == nil || !strings.Contains(err.Error(), `D:\pg\bin`) {
		t.Fatalf("expected an error naming the folder, got %v", err)
	}
}

func TestFindToolsOnPath(t *testing.T) {
	env := fakeEnv("linux", map[string]string{
		"pg_dump": "/usr/bin/pg_dump", "pg_restore": "/usr/bin/pg_restore",
	}, nil)
	found, err := FindTools("", env)
	if err != nil || len(found) != 1 || found[0].PgDump != "/usr/bin/pg_dump" {
		t.Fatalf("got %+v, %v", found, err)
	}
}

func TestFindToolsInTheNewestWindowsInstall(t *testing.T) {
	env := fakeEnv("windows", nil,
		[]string{`C:\Program Files\PostgreSQL\9.6`, `C:\Program Files\PostgreSQL\16`,
			`C:\Program Files\PostgreSQL\18`},
		`C:\Program Files\PostgreSQL\16\bin\pg_dump.exe`,
		`C:\Program Files\PostgreSQL\16\bin\pg_restore.exe`,
		`C:\Program Files\PostgreSQL\18\bin\pg_dump.exe`,
		`C:\Program Files\PostgreSQL\18\bin\pg_restore.exe`,
	)
	found, err := FindTools("", env)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found[0].PgDump != `C:\Program Files\PostgreSQL\18\bin\pg_dump.exe` ||
		found[1].PgDump != `C:\Program Files\PostgreSQL\16\bin\pg_dump.exe` {
		t.Fatalf("expected the installs newest first (18, not 9.6 by string order), got %+v", found)
	}
}

func TestAnOldVersionOnPathDoesNotHideANewerInstall(t *testing.T) {
	env := fakeEnv("windows",
		map[string]string{"pg_dump": `C:\old\pg_dump.exe`, "pg_restore": `C:\old\pg_restore.exe`},
		[]string{`C:\Program Files\PostgreSQL\18`},
		`C:\Program Files\PostgreSQL\18\bin\pg_dump.exe`,
		`C:\Program Files\PostgreSQL\18\bin\pg_restore.exe`,
	)
	found, err := FindTools("", env)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found[0].PgDump != `C:\old\pg_dump.exe` ||
		found[1].PgDump != `C:\Program Files\PostgreSQL\18\bin\pg_dump.exe` {
		t.Fatalf("expected PATH first, then the install, got %+v", found)
	}
}

func TestRunErrorsAreValidUTF8(t *testing.T) {
	// A Windows code-page message (é in CP1252 is 0xE9) cut anywhere must still be stored.
	msg := strings.Repeat("é", 400) + "\xe9 fin"
	got := ExecRunner{}.Run(context.Background(), Command{
		Path: "sh", Args: []string{"-c", `printf '%s' "$MSG" >&2; exit 1`},
		Env: []string{"MSG=" + msg},
	})
	if got == nil {
		t.Fatal("expected an error")
	}
	if !utf8.ValidString(got.Error()) {
		t.Fatalf("the error must be valid UTF-8: %q", got.Error())
	}
	if !strings.HasSuffix(got.Error(), "? fin") {
		t.Fatalf("expected the end of stderr with the bad byte replaced, got %q", got.Error())
	}
}

func TestNoToolsAnywhereSaysWhatToDo(t *testing.T) {
	_, err := FindTools("", fakeEnv("windows", nil, nil))
	if err == nil || !strings.Contains(err.Error(), "PG_BIN_DIR") {
		t.Fatalf("expected advice to set PG_BIN_DIR, got %v", err)
	}
}

type versionRunner struct{ out string }

func (v versionRunner) Run(_ context.Context, cmd Command) error {
	_, err := io.WriteString(cmd.Stdout, v.out)
	return err
}

func TestToolVersion(t *testing.T) {
	for out, want := range map[string]int{
		"pg_dump (PostgreSQL) 18.6\n":                      18,
		"pg_dump (PostgreSQL) 16.4 (Debian 16.4-1.pgdg)\n": 16,
		"pg_dump (PostgreSQL) 9.6.24\n":                    9,
	} {
		major, full, err := ToolVersion(context.Background(), versionRunner{out}, "pg_dump")
		if err != nil || major != want || full != strings.TrimSpace(out) {
			t.Errorf("%q: got %d %q %v", out, major, full, err)
		}
	}
	if _, _, err := ToolVersion(context.Background(), versionRunner{"nonsense"}, "x"); err == nil {
		t.Error("expected an error for output without a version")
	}
}

func TestCheckVersion(t *testing.T) {
	if err := CheckVersion(18, 180006); err != nil {
		t.Fatal(err)
	}
	if err := CheckVersion(19, 180006); err != nil {
		t.Fatal("a newer pg_dump can back up an older server")
	}
	err := CheckVersion(16, 180006)
	if err == nil || !strings.Contains(err.Error(), "PostgreSQL 18") {
		t.Fatalf("expected advice to install the 18 tools, got %v", err)
	}
	if !errors.Is(err, ErrToolTooOld) {
		t.Fatal("expected ErrToolTooOld")
	}
}
