package config

import (
	"bytes"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ilyakaznacheev/cleanenv"
	"github.com/joho/godotenv"
)

type Config struct {
	DBUser        string `env:"POSTGRES_USER"`
	DBName        string `env:"POSTGRES_DB"`
	DBPass        string `env:"POSTGRES_PASSWORD"`
	DBHost        string `env:"DB_HOST"           env-default:"localhost"`
	DBPort        string `env:"DB_PORT"           env-default:"5432"`
	Port          string `env:"PHARMACY_PORT"     env-default:"8000"`
	CSRFKey       string `env:"CSRF_KEY"`
	SessionSecret string `env:"SESSION_SECRET"`
	// TrustProxyHeaders: the app is behind a proxy that sets X-Forwarded-For, so the sign-in
	// limit per client address reads the address from it (T-150, ClientAddr).
	TrustProxyHeaders bool `env:"TRUST_PROXY_HEADERS" env-default:"false"`

	// Backups (T-026); see docs/backups.md. BackupDir empty means a "backups" folder beside the
	// executable. BackupCopyDir empty means no copy; a copy also needs BackupPassword, which
	// encrypts it. PgBinDir empty means pg_dump is looked for on PATH, then (on Windows) in the
	// newest C:\Program Files\PostgreSQL\<version>\bin.
	BackupEnabled  bool   `env:"BACKUP_ENABLED"   env-default:"true"`
	BackupDir      string `env:"BACKUP_DIR"`
	BackupCopyDir  string `env:"BACKUP_COPY_DIR"`
	BackupPassword string `env:"BACKUP_PASSWORD"`
	BackupKeepDays int    `env:"BACKUP_KEEP_DAYS" env-default:"14"`
	PgBinDir       string `env:"PG_BIN_DIR"`
}

// Conf is the settings the program runs with. main sets it from Load before anything reads it;
// tests set it themselves.
var Conf = &Config{}

// EnvFileVar names a settings file to read instead of the default places (see Load).
const EnvFileVar = "PHARMACY_ENV_FILE"

// MinSessionSecretLength is the shortest SESSION_SECRET the server starts with, in characters.
const MinSessionSecretLength = 32

// secretFileKeys are the settings that may instead be read from a file named by <key>_FILE, the
// way Docker and Kubernetes hand secrets to a program.
var secretFileKeys = []string{"SESSION_SECRET", "CSRF_KEY", "POSTGRES_PASSWORD", "BACKUP_PASSWORD"}

// Load reads the settings when the program starts (T-028); nothing is built into the program.
// Environment variables come first, and an empty one counts as unset. Settings files fill in only
// what they leave unset: the file named by PHARMACY_ENV_FILE alone, else .env beside the program
// and then config/.env in the working folder (go run . from backend/), the first one found
// winning for each setting. It returns the files it read, none being fine: Docker passes the
// environment. A secret in secretFileKeys may be given as <key>_FILE.
func Load() (*Config, []string, error) {
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	}
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	return load(exe, cwd, os.TempDir())
}

func load(exe, cwd, tempDir string) (*Config, []string, error) {
	files, err := findEnvFiles(exe, cwd, tempDir)
	if err != nil {
		return nil, nil, err
	}
	perFile := make([]map[string]string, len(files))
	for i, file := range files {
		if perFile[i], err = readEnvFile(file); err != nil {
			return nil, files, err
		}
	}
	// Secrets are kept out of the environment, which child processes (pg_dump) inherit, unless
	// they were already in it.
	secrets := map[string]string{}
	for _, key := range secretFileKeys {
		value, err := resolveSecret(key, files, perFile)
		if err != nil {
			return nil, files, err
		}
		secrets[key] = value
	}
	for _, values := range perFile {
		for k, v := range values {
			if v == "" || isSecretKey(k) || os.Getenv(k) != "" {
				continue
			}
			// Earlier files have filled theirs, so this only sets what is still unset.
			if err := os.Setenv(k, v); err != nil {
				return nil, files, fmt.Errorf("setting %s: %w", k, err)
			}
		}
	}
	// cleanenv takes a set but empty variable over a default (DB_HOST= would mean no host).
	for _, k := range configKeys() {
		if v, ok := os.LookupEnv(k); ok && v == "" {
			os.Unsetenv(k)
		}
	}
	var c Config
	if err := cleanenv.ReadEnv(&c); err != nil {
		return nil, files, fmt.Errorf("reading the settings: %w", err)
	}
	c.SessionSecret = secrets["SESSION_SECRET"]
	c.CSRFKey = secrets["CSRF_KEY"]
	c.DBPass = secrets["POSTGRES_PASSWORD"]
	c.BackupPassword = secrets["BACKUP_PASSWORD"]
	return &c, files, nil
}

// readEnvFile reads one settings file. A parse error names only the file: godotenv's own message
// quotes the text it stopped at, which can be a password.
func readEnvFile(file string) (map[string]string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("reading the settings file: %w", err)
	}
	values, err := godotenv.UnmarshalBytes(withoutBOM(b))
	if err != nil {
		return nil, fmt.Errorf("the settings file %s isn't NAME=value lines: check its quotes "+
			"and setting names (the details are left out, as they may hold a secret)", file)
	}
	return values, nil
}

// withoutBOM drops a UTF-8 byte order mark, which Windows PowerShell 5 and older Notepad write
// at the start of a file and godotenv would read as part of the first name.
func withoutBOM(b []byte) []byte {
	return bytes.TrimPrefix(b, []byte("\xEF\xBB\xBF"))
}

// DatabaseURL is the connection URL for the database. The user and password are escaped: a
// password with # / @ ? % or a space would otherwise break the URL.
func (c *Config) DatabaseURL() string {
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(c.DBUser, c.DBPass),
		Host:     net.JoinHostPort(c.DBHost, c.DBPort),
		Path:     "/" + c.DBName,
		RawQuery: "sslmode=disable",
	}
	return u.String()
}

func isSecretKey(k string) bool {
	return slices.Contains(secretFileKeys, strings.TrimSuffix(k, "_FILE"))
}

// configKeys are the variable names Config reads.
func configKeys() []string {
	t := reflect.TypeFor[Config]()
	keys := make([]string, 0, t.NumField())
	for i := range t.NumField() {
		if k := t.Field(i).Tag.Get("env"); k != "" {
			keys = append(keys, k)
		}
	}
	return keys
}

// findEnvFiles lists the settings files to read, the first winning.
func findEnvFiles(exe, cwd, tempDir string) ([]string, error) {
	if named := os.Getenv(EnvFileVar); named != "" {
		if _, err := os.Stat(named); err != nil {
			return nil, fmt.Errorf("%s is %s, which can't be read: %w", EnvFileVar, named, err)
		}
		return []string{named}, nil
	}
	var candidates, found []string
	if exe != "" && !builtByGoRun(exe, tempDir) {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), ".env"))
	}
	candidates = append(candidates, filepath.Join(cwd, "config", ".env"))
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() && !slices.Contains(found, c) {
			found = append(found, c)
		}
	}
	return found, nil
}

// builtByGoRun reports whether exe is a throwaway build (go run, go test) rather than an
// installed program; a .env beside it is not anyone's settings.
func builtByGoRun(exe, tempDir string) bool {
	for _, part := range strings.Split(filepath.ToSlash(filepath.Dir(exe)), "/") {
		if goBuildDir.MatchString(part) {
			return true
		}
	}
	rel, err := filepath.Rel(tempDir, exe)
	if runtime.GOOS == "windows" {
		rel, err = filepath.Rel(strings.ToLower(tempDir), strings.ToLower(exe))
	}
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// goBuildDir is the folder go run and go test build in (go-build123456).
var goBuildDir = regexp.MustCompile(`^go-build[0-9]+$`)

// resolveSecret returns the secret key, from <key> or the file named by <key>_FILE, taken from
// the environment if either is set there, else from the first settings file that sets either.
// Both set in the same place is refused. Errors name the setting and the file, never the secret.
func resolveSecret(key string, files []string, perFile []map[string]string) (string, error) {
	value, path := os.Getenv(key), os.Getenv(key+"_FILE")
	where, inFile := "the environment", false
	for i := 0; value == "" && path == "" && i < len(files); i++ {
		value, path, where, inFile = perFile[i][key], perFile[i][key+"_FILE"], files[i], true
	}
	switch {
	case value != "" && path != "":
		return "", fmt.Errorf("%s and %s_FILE are both set in %s; set only one", key, key, where)
	case path == "":
		return value, nil
	}
	// A relative path in a settings file is beside that file: a Windows service starts in
	// C:\Windows\System32, not the program's folder.
	if inFile && !filepath.IsAbs(path) {
		path = filepath.Join(filepath.Dir(where), path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s_FILE: %w", key, err)
	}
	secret := strings.TrimRight(string(withoutBOM(b)), "\r\n")
	if secret == "" {
		return "", fmt.Errorf("%s_FILE: %s is empty", key, path)
	}
	return secret, nil
}

// ValidateDatabase checks the settings needed to reach the database. files are what Load read.
func (c *Config) ValidateDatabase(files []string) error {
	var missing []string
	if c.DBUser == "" {
		missing = append(missing, "POSTGRES_USER")
	}
	if c.DBName == "" {
		missing = append(missing, "POSTGRES_DB")
	}
	return missingError(missing, files)
}

func missingError(missing, files []string) error {
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("missing %s. Set them in the environment or the settings file; %s",
		strings.Join(missing, ", "), settingsSource(files))
}

func settingsSource(files []string) string {
	if len(files) > 0 {
		return "settings files read: " + strings.Join(files, ", ")
	}
	return "no settings file was found (looked for " + EnvFileVar +
		", .env beside the program, then config/.env in the working folder)"
}

// ValidateForServer checks what the server can't run without; the healthcheck and decrypt-backup
// commands don't need these. files are what Load read. Errors never show a value.
func (c *Config) ValidateForServer(files []string) error {
	var missing []string
	if c.DBUser == "" {
		missing = append(missing, "POSTGRES_USER")
	}
	if c.DBName == "" {
		missing = append(missing, "POSTGRES_DB")
	}
	if c.SessionSecret == "" {
		missing = append(missing, "SESSION_SECRET")
	}
	if err := missingError(missing, files); err != nil {
		return err
	}
	if n := utf8.RuneCountInString(c.SessionSecret); n < MinSessionSecretLength {
		return fmt.Errorf("SESSION_SECRET is %d characters; it must be at least %d (%s)",
			n, MinSessionSecretLength, settingsSource(files))
	}
	return nil
}
