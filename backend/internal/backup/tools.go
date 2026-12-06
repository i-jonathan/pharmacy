package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// Command is one run of an external program.
type Command struct {
	Path  string
	Args  []string
	Env   []string // added to the server's own environment
	Stdin io.Reader
	// Stdout receives the program's output; nil discards it.
	Stdout io.Writer
}

// Runner runs external programs; tests replace it.
type Runner interface {
	Run(ctx context.Context, cmd Command) error
}

// ExecRunner runs programs for real. A failure's error carries the end of what the program wrote
// to stderr, which is where pg_dump and pg_restore explain themselves.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, c Command) error {
	cmd := exec.CommandContext(ctx, c.Path, c.Args...)
	cmd.Env = append(os.Environ(), c.Env...)
	cmd.Stdin = c.Stdin
	cmd.Stdout = c.Stdout
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// On Windows, stderr may be in the local code page: keep it valid UTF-8 (the database
		// refuses anything else), and cut it at a character boundary.
		msg := strings.TrimSpace(strings.ToValidUTF8(stderr.String(), "?"))
		if runes := []rune(msg); len(runes) > 500 {
			msg = "…" + string(runes[len(runes)-500:])
		}
		if msg == "" {
			return fmt.Errorf("%s: %w", filepath.Base(c.Path), err)
		}
		return fmt.Errorf("%s: %w: %s", filepath.Base(c.Path), err, msg)
	}
	return nil
}

// Tools are the PostgreSQL programs a backup needs.
type Tools struct {
	PgDump    string
	PgRestore string
}

// ToolEnv is what FindTools looks at; tests replace it.
type ToolEnv struct {
	GOOS     string
	LookPath func(name string) (string, error)
	Glob     func(pattern string) ([]string, error)
	Exists   func(path string) bool
}

// DefaultToolEnv looks at the real machine.
func DefaultToolEnv() ToolEnv {
	return ToolEnv{
		GOOS:     runtime.GOOS,
		LookPath: exec.LookPath,
		Glob:     filepath.Glob,
		Exists: func(path string) bool {
			info, err := os.Stat(path)
			return err == nil && !info.IsDir()
		},
	}
}

// windowsInstalls is where the PostgreSQL Windows installer puts each version.
const windowsInstalls = `C:\Program Files\PostgreSQL`

// FindTools lists where pg_dump and pg_restore are, best first: only binDir when it is set,
// otherwise PATH, then (on Windows, where the installer doesn't add them to PATH) each
// C:\Program Files\PostgreSQL\<version>\bin, newest first. The caller picks the first one new
// enough for the server, so an old version left on PATH doesn't hide a newer install.
func FindTools(binDir string, env ToolEnv) ([]Tools, error) {
	if binDir != "" {
		tools := toolsIn(binDir, env.GOOS)
		if !env.Exists(tools.PgDump) || !env.Exists(tools.PgRestore) {
			return nil, fmt.Errorf("pg_dump and pg_restore are not in PG_BIN_DIR (%s)", binDir)
		}
		return []Tools{tools}, nil
	}

	var found []Tools
	dump, dumpErr := env.LookPath("pg_dump")
	restore, restoreErr := env.LookPath("pg_restore")
	if dumpErr == nil && restoreErr == nil {
		found = append(found, Tools{PgDump: dump, PgRestore: restore})
	}
	if env.GOOS == "windows" {
		installs, _ := env.Glob(windowsInstalls + `\*`)
		sort.Slice(installs, func(i, j int) bool {
			return installVersion(installs[i]) > installVersion(installs[j])
		})
		for _, install := range installs {
			tools := toolsIn(install+`\bin`, env.GOOS)
			if env.Exists(tools.PgDump) && env.Exists(tools.PgRestore) {
				found = append(found, tools)
			}
		}
	}
	if len(found) == 0 {
		return nil, errors.New("pg_dump and pg_restore were not found: install the PostgreSQL " +
			"command-line tools, or set PG_BIN_DIR to the folder that holds them")
	}
	return found, nil
}

func toolsIn(dir, goos string) Tools {
	if goos == "windows" {
		dir = strings.TrimRight(dir, `\/`)
		return Tools{PgDump: dir + `\pg_dump.exe`, PgRestore: dir + `\pg_restore.exe`}
	}
	return Tools{PgDump: filepath.Join(dir, "pg_dump"), PgRestore: filepath.Join(dir, "pg_restore")}
}

// installVersion reads the version from an install folder such as ...\PostgreSQL\18 or \9.6.
func installVersion(path string) float64 {
	base := path[strings.LastIndexAny(path, `\/`)+1:]
	v, err := strconv.ParseFloat(base, 64)
	if err != nil {
		return -1
	}
	return v
}

var versionPattern = regexp.MustCompile(`\(PostgreSQL\) (\d+)(\.\d+)*`)

// ToolVersion runs a tool with --version and returns its major version and the line it printed.
func ToolVersion(ctx context.Context, r Runner, path string) (int, string, error) {
	var out bytes.Buffer
	if err := r.Run(
		ctx, Command{Path: path, Args: []string{"--version"}, Stdout: &out},
	); err != nil {
		return 0, "", err
	}
	line := strings.TrimSpace(out.String())
	m := versionPattern.FindStringSubmatch(line)
	if m == nil {
		return 0, line, fmt.Errorf("can't read the version from %q", line)
	}
	major, _ := strconv.Atoi(m[1])
	return major, line, nil
}

// ErrToolTooOld is returned when pg_dump is older than the server it would back up.
var ErrToolTooOld = errors.New("pg_dump is older than the database server")

// CheckVersion refuses a pg_dump older than the server: pg_dump won't back up a newer server.
// serverVersionNum is Postgres's server_version_num (180006 for 18.6).
func CheckVersion(toolMajor, serverVersionNum int) error {
	serverMajor := serverVersionNum / 10000
	if toolMajor < serverMajor {
		return fmt.Errorf("%w: pg_dump %d can't back up a PostgreSQL %d server; install the "+
			"PostgreSQL %d tools (or set PG_BIN_DIR to them)",
			ErrToolTooOld, toolMajor, serverMajor, serverMajor)
	}
	return nil
}
