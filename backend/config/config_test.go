package config

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cleanEnv unsets every setting for the test and restores them after it. Loading a settings file
// sets variables in the process, and an empty variable would still count as set.
func cleanEnv(t *testing.T) {
	t.Helper()
	keys := append(configKeys(), EnvFileVar)
	for _, k := range secretFileKeys {
		keys = append(keys, k+"_FILE")
	}
	for _, k := range keys {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// places is a layout with an installed program (exe) and a working folder (cwd).
type places struct{ exe, cwd, tmp string }

func newPlaces(t *testing.T) places {
	t.Helper()
	root := t.TempDir()
	p := places{
		exe: filepath.Join(root, "install", "pharmacy.exe"),
		cwd: filepath.Join(root, "work"),
		tmp: filepath.Join(root, "tmp"),
	}
	for _, d := range []string{filepath.Dir(p.exe), p.cwd, p.tmp} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func (p places) load() (*Config, string, error) {
	c, files, err := load(p.exe, p.cwd, p.tmp)
	return c, strings.Join(files, ","), err
}

func TestLoadReadsTheFileBesideTheProgram(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	file := writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"),
		"POSTGRES_USER=shop\nPHARMACY_PORT=9000\n")
	dev := writeFile(t, filepath.Join(p.cwd, "config", ".env"), "POSTGRES_USER=dev\n")

	c, used, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if used != file+","+dev {
		t.Errorf("used %q, want %q then %q", used, file, dev)
	}
	if c.DBUser != "shop" || c.Port != "9000" {
		t.Errorf("got user %q port %q, want shop 9000", c.DBUser, c.Port)
	}
}

func TestLoadFallsBackToConfigEnvInTheWorkingFolder(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	file := writeFile(t, filepath.Join(p.cwd, "config", ".env"), "POSTGRES_USER=dev\n")

	c, used, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if used != file || c.DBUser != "dev" {
		t.Errorf("used %q user %q, want %q dev", used, c.DBUser, file)
	}
}

func TestLoadSkipsBesideTheProgramUnderGoRun(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	// go run builds into the temp folder; a .env there is nobody's settings.
	p.exe = filepath.Join(p.tmp, "go-build123", "b001", "exe", "pharmacy")
	writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"), "POSTGRES_USER=stray\n")
	file := writeFile(t, filepath.Join(p.cwd, "config", ".env"), "POSTGRES_USER=dev\n")

	c, used, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if used != file || c.DBUser != "dev" {
		t.Errorf("used %q user %q, want %q dev", used, c.DBUser, file)
	}
}

func TestLoadNamedFileWinsOverTheDefaultPlaces(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"), "POSTGRES_USER=shop\n")
	named := writeFile(t, filepath.Join(t.TempDir(), "shop.env"), "POSTGRES_USER=named\n")
	t.Setenv(EnvFileVar, named)

	c, used, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if used != named || c.DBUser != "named" {
		t.Errorf("used %q user %q, want %q named", used, c.DBUser, named)
	}
}

func TestLoadRefusesAMissingNamedFile(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	missing := filepath.Join(t.TempDir(), "nope.env")
	t.Setenv(EnvFileVar, missing)

	_, _, err := p.load()
	if err == nil || !strings.Contains(err.Error(), missing) {
		t.Fatalf("want an error naming %q, got %v", missing, err)
	}
}

func TestLoadEnvironmentWinsOverTheFile(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"),
		"POSTGRES_USER=file\nPOSTGRES_DB=file\n")
	t.Setenv("POSTGRES_USER", "env")

	c, _, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DBUser != "env" || c.DBName != "file" {
		t.Errorf("got user %q db %q, want env file", c.DBUser, c.DBName)
	}
}

func TestLoadWithNoFileUsesTheEnvironment(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	t.Setenv("POSTGRES_USER", "env")

	c, used, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if used != "" || c.DBUser != "env" || c.Port != "8000" {
		t.Errorf("used %q user %q port %q, want none env 8000", used, c.DBUser, c.Port)
	}
}

func TestLoadRefusesAFileItCannotRead(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	file := writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"), "POSTGRES_USER='unclosed\n")

	_, _, err := p.load()
	if err == nil || !strings.Contains(err.Error(), file) {
		t.Fatalf("want an error naming %q, got %v", file, err)
	}
}

func TestLoadRefusesABadNumber(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	t.Setenv("BACKUP_KEEP_DAYS", "two weeks")

	if _, _, err := p.load(); err == nil {
		t.Fatal("want an error for BACKUP_KEEP_DAYS=two weeks")
	}
}

func TestLoadReadsASecretFromTheFileNamedInXFile(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	secret := writeFile(t, filepath.Join(t.TempDir(), "secret"), "s3cret value\r\n")
	t.Setenv("SESSION_SECRET_FILE", secret)
	// _FILE settings may come from the settings file too.
	pw := writeFile(t, filepath.Join(t.TempDir(), "pw"), "db-pass\n")
	writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"), "POSTGRES_PASSWORD_FILE="+pw+"\n")

	c, _, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if c.SessionSecret != "s3cret value" || c.DBPass != "db-pass" {
		t.Errorf("got secret %q pass %q", c.SessionSecret, c.DBPass)
	}
}

// A program built in backend/ sits beside compose's Postgres-only .env; config/.env still fills
// in the rest.
func TestLoadFillsInFromEveryFileFirstOneWinning(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"), "POSTGRES_USER=beside\n")
	writeFile(t, filepath.Join(p.cwd, "config", ".env"),
		"POSTGRES_USER=dev\nSESSION_SECRET=from-config\n")

	c, _, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DBUser != "beside" || c.SessionSecret != "from-config" {
		t.Errorf("got user %q secret %q, want beside from-config", c.DBUser, c.SessionSecret)
	}
}

func TestLoadEnvironmentSecretFileBeatsTheSettingsFile(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"), "SESSION_SECRET=from-env-file\n")
	t.Setenv("SESSION_SECRET_FILE", writeFile(t, filepath.Join(t.TempDir(), "s"), "docker\n"))

	c, _, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if c.SessionSecret != "docker" {
		t.Errorf("got %q, want the Docker secret", c.SessionSecret)
	}
}

func TestLoadEnvironmentSecretBeatsASecretFileInTheSettingsFile(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"),
		"CSRF_KEY_FILE="+filepath.Join(t.TempDir(), "missing")+"\n")
	t.Setenv("CSRF_KEY", "env")

	c, _, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if c.CSRFKey != "env" {
		t.Errorf("got %q, want env", c.CSRFKey)
	}
}

func TestLoadRefusesASecretSetTwiceInTheSettingsFile(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	k := writeFile(t, filepath.Join(t.TempDir(), "k"), "key")
	writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"), "CSRF_KEY=a\nCSRF_KEY_FILE="+k+"\n")

	_, _, err := p.load()
	if err == nil || !strings.Contains(err.Error(), "CSRF_KEY") {
		t.Fatalf("want an error naming CSRF_KEY, got %v", err)
	}
}

func TestLoadTakesAnEmptyVariableAsUnset(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"), "SESSION_SECRET=from-file\nDB_HOST=\n")
	t.Setenv("SESSION_SECRET", "")
	t.Setenv("PHARMACY_PORT", "")

	c, _, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if c.SessionSecret != "from-file" || c.Port != "8000" || c.DBHost != "localhost" {
		t.Errorf("got secret %q port %q host %q, want from-file 8000 localhost",
			c.SessionSecret, c.Port, c.DBHost)
	}
}

func TestBuiltByGoRun(t *testing.T) {
	sep := string(filepath.Separator)
	tmp := sep + filepath.Join("srv", "app")
	cases := map[string]bool{
		filepath.Join(tmp, "go-run-1", "pharmacy"):              true,
		sep + filepath.Join("srv", "app-prod", "pharmacy"):      false,
		sep + filepath.Join("home", "go-build9", "x", "pharma"): true,
		sep + filepath.Join("opt", "pharmacy", "pharmacy"):      false,
		sep + filepath.Join("srv", "go-builds", "pharmacy"):     false,
	}
	for exe, want := range cases {
		if got := builtByGoRun(exe, tmp); got != want {
			t.Errorf("builtByGoRun(%q, %q) = %v, want %v", exe, tmp, got, want)
		}
	}
}

func TestLoadRefusesASecretSetTwice(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	t.Setenv("CSRF_KEY", "direct")
	t.Setenv("CSRF_KEY_FILE", writeFile(t, filepath.Join(t.TempDir(), "k"), "from file"))

	_, _, err := p.load()
	if err == nil || !strings.Contains(err.Error(), "CSRF_KEY") {
		t.Fatalf("want an error naming CSRF_KEY, got %v", err)
	}
}

func TestLoadRefusesAnUnreadableSecretFileWithoutShowingIt(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	t.Setenv("BACKUP_PASSWORD_FILE", filepath.Join(t.TempDir(), "missing"))

	_, _, err := p.load()
	if err == nil || !strings.Contains(err.Error(), "BACKUP_PASSWORD_FILE") {
		t.Fatalf("want an error naming BACKUP_PASSWORD_FILE, got %v", err)
	}
}

func TestLoadRefusesAnEmptySecretFile(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	t.Setenv("SESSION_SECRET_FILE", writeFile(t, filepath.Join(t.TempDir(), "s"), "\n"))

	_, _, err := p.load()
	if err == nil || !strings.Contains(err.Error(), "SESSION_SECRET_FILE") {
		t.Fatalf("want an error naming SESSION_SECRET_FILE, got %v", err)
	}
}

func validConfig() Config {
	return Config{
		DBUser: "shop", DBName: "pharmacy",
		SessionSecret: strings.Repeat("s", MinSessionSecretLength),
	}
}

func TestValidateForServerAcceptsTheRequiredSettings(t *testing.T) {
	c := validConfig()
	if err := c.ValidateForServer([]string{"/opt/pharmacy/.env"}); err != nil {
		t.Fatal(err)
	}
}

func TestValidateForServerNamesEveryMissingSetting(t *testing.T) {
	var c Config
	err := c.ValidateForServer([]string{"/opt/pharmacy/.env"})
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{
		"POSTGRES_USER", "POSTGRES_DB", "SESSION_SECRET", "/opt/pharmacy/.env",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}

func TestValidateForServerSaysWhereItLookedWhenNoFileWasFound(t *testing.T) {
	var c Config
	err := c.ValidateForServer(nil)
	if err == nil || !strings.Contains(err.Error(), "no settings file") {
		t.Fatalf("want an error saying no settings file was found, got %v", err)
	}
}

func TestValidateForServerRefusesAShortSessionSecret(t *testing.T) {
	c := validConfig()
	c.SessionSecret = strings.Repeat("s", MinSessionSecretLength-1)
	c.SessionSecret += "é" // counted as one character, not two bytes
	if err := c.ValidateForServer([]string{"f"}); err != nil {
		t.Fatalf("a %d-character secret is long enough: %v", MinSessionSecretLength, err)
	}
	c.SessionSecret = strings.Repeat("s", MinSessionSecretLength-1)
	err := c.ValidateForServer([]string{"f"})
	if err == nil || !strings.Contains(err.Error(), "SESSION_SECRET") {
		t.Fatalf("want an error naming SESSION_SECRET, got %v", err)
	}
	if strings.Contains(err.Error(), c.SessionSecret) {
		t.Error("the error must not show the secret")
	}
}

func TestLoadParseErrorDoesNotShowTheFile(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	file := writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"),
		"POSTGRES_PASSWORD='pa$s #1\nBACKUP-PASSWORD=x\nSESSION_SECRET=hush\n")

	_, _, err := p.load()
	if err == nil || !strings.Contains(err.Error(), file) {
		t.Fatalf("want an error naming %q, got %v", file, err)
	}
	for _, secret := range []string{"pa$s", "hush"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error %q shows a secret", err)
		}
	}
}

// The first file that gives a secret, in either form, decides it.
func TestLoadSecretFromTheFirstFileThatGivesIt(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"), "POSTGRES_PASSWORD=beside\n")
	pw := writeFile(t, filepath.Join(t.TempDir(), "pg"), "mounted\n")
	writeFile(t, filepath.Join(p.cwd, "config", ".env"), "POSTGRES_PASSWORD_FILE="+pw+"\n")

	c, _, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DBPass != "beside" {
		t.Errorf("got %q, want the first file's value", c.DBPass)
	}
}

func TestLoadKeepsSecretsFromFilesOutOfTheEnvironment(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	secret := writeFile(t, filepath.Join(t.TempDir(), "s"), "mounted\n")
	t.Setenv("SESSION_SECRET_FILE", secret)
	writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"),
		"BACKUP_PASSWORD=from-file\nPOSTGRES_USER=shop\n")

	c, _, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if c.SessionSecret != "mounted" || c.BackupPassword != "from-file" || c.DBUser != "shop" {
		t.Fatalf("got %q %q %q", c.SessionSecret, c.BackupPassword, c.DBUser)
	}
	// pg_dump and pg_restore inherit the environment.
	for _, k := range []string{"SESSION_SECRET", "BACKUP_PASSWORD"} {
		if v := os.Getenv(k); v != "" {
			t.Errorf("%s is in the environment", k)
		}
	}
}

func TestValidateDatabaseNamesTheMissingSettings(t *testing.T) {
	c := validConfig()
	c.SessionSecret = ""
	if err := c.ValidateDatabase(nil); err != nil {
		t.Fatalf("the database needs no session secret: %v", err)
	}
	c.DBName = ""
	err := c.ValidateDatabase(nil)
	if err == nil || !strings.Contains(err.Error(), "POSTGRES_DB") {
		t.Fatalf("want an error naming POSTGRES_DB, got %v", err)
	}
}

func TestLoadReadsAFileWithAByteOrderMark(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	writeFile(t, filepath.Join(filepath.Dir(p.exe), ".env"), "\xEF\xBB\xBFPOSTGRES_USER=shop\n")
	writeFile(t, filepath.Join(filepath.Dir(p.exe), "secret"), "\xEF\xBB\xBFbom-secret\r\n")
	t.Setenv("SESSION_SECRET_FILE", filepath.Join(filepath.Dir(p.exe), "secret"))

	c, _, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DBUser != "shop" || c.SessionSecret != "bom-secret" {
		t.Errorf("got user %q secret %q", c.DBUser, c.SessionSecret)
	}
}

func TestLoadReadsARelativeSecretFileBesideTheSettingsFile(t *testing.T) {
	cleanEnv(t)
	p := newPlaces(t)
	dir := filepath.Dir(p.exe)
	writeFile(t, filepath.Join(dir, "session.txt"), "beside\n")
	writeFile(t, filepath.Join(dir, ".env"), "SESSION_SECRET_FILE=session.txt\n")

	c, _, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if c.SessionSecret != "beside" {
		t.Errorf("got %q, want the file beside the settings file", c.SessionSecret)
	}
}

func TestDatabaseURLEscapesTheUserAndPassword(t *testing.T) {
	c := Config{
		DBUser: "shop@x", DBPass: "pa$s #1/?%", DBHost: "localhost", DBPort: "5432",
		DBName: "pharmacy",
	}
	u, err := url.Parse(c.DatabaseURL())
	if err != nil {
		t.Fatal(err)
	}
	pass, _ := u.User.Password()
	if u.User.Username() != "shop@x" || pass != c.DBPass || u.Host != "localhost:5432" ||
		u.Path != "/pharmacy" || u.Query().Get("sslmode") != "disable" {
		t.Errorf("%s does not round-trip", c.DatabaseURL())
	}
}
