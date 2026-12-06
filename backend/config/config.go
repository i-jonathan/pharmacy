package config

import (
	_ "embed"
	"os"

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

//go:embed .env
var envFile string

var Conf = func() *Config {
	m, err := godotenv.Unmarshal(envFile)
	if err != nil {
		panic(err)
	}

	for k, v := range m {
		os.Setenv(k, v)
	}

	var c Config
	err = cleanenv.ReadEnv(&c)
	if err != nil {
		panic(err)
	}
	return &c
}()
