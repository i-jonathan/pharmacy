package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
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
	fromFiles := map[string]string{}
	for _, file := range files {
		values, err := godotenv.Read(file)
		if err != nil {
			return nil, files, fmt.Errorf("reading the settings file %s: %w", file, err)
		}
		for k, v := range values {
			if _, taken := fromFiles[k]; !taken && v != "" {
				fromFiles[k] = v
			}
		}
	}
	// Secrets first: an environment <key>_FILE beats a <key> in a file, and the other way round.
	for _, key := range secretFileKeys {
		if err := resolveSecret(key, fromFiles); err != nil {
			return nil, files, err
		}
		delete(fromFiles, key)
		delete(fromFiles, key+"_FILE")
	}
	for k, v := range fromFiles {
		if os.Getenv(k) == "" {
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
	return &c, files, nil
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
	if strings.Contains(filepath.ToSlash(exe), "/go-build") {
		return true
	}
	rel, err := filepath.Rel(tempDir, exe)
	if runtime.GOOS == "windows" {
		rel, err = filepath.Rel(strings.ToLower(tempDir), strings.ToLower(exe))
	}
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// resolveSecret sets key from <key>_FILE when that is how it is given. The environment beats the
// settings files: an environment value or <key>_FILE wins, and both set in the same place is
// refused. Errors name the setting and the file, never the secret.
func resolveSecret(key string, fromFiles map[string]string) error {
	envValue, envPath := os.Getenv(key), os.Getenv(key+"_FILE")
	var path string
	switch {
	case envValue != "" && envPath != "":
		return fmt.Errorf("%s and %s_FILE are both set in the environment; set only one", key, key)
	case envValue != "":
		return nil
	case envPath != "":
		path = envPath
	case fromFiles[key] != "" && fromFiles[key+"_FILE"] != "":
		return fmt.Errorf("%s and %s_FILE are both set in the settings file; set only one",
			key, key)
	case fromFiles[key+"_FILE"] != "":
		path = fromFiles[key+"_FILE"]
	default:
		return os.Setenv(key, fromFiles[key])
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%s_FILE: %w", key, err)
	}
	value := strings.TrimRight(string(b), "\r\n")
	if value == "" {
		return fmt.Errorf("%s_FILE: %s is empty", key, path)
	}
	if err := os.Setenv(key, value); err != nil {
		return fmt.Errorf("%s_FILE: %w", key, err)
	}
	return nil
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
	where := "no settings file was found (looked for " + EnvFileVar +
		", .env beside the program, then config/.env in the working folder)"
	if len(files) > 0 {
		where = "settings files read: " + strings.Join(files, ", ")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing %s. Set them in the environment or the settings "+
			"file; %s", strings.Join(missing, ", "), where)
	}
	if n := utf8.RuneCountInString(c.SessionSecret); n < MinSessionSecretLength {
		return fmt.Errorf("SESSION_SECRET is %d characters; it must be at least %d (%s)",
			n, MinSessionSecretLength, where)
	}
	return nil
}
