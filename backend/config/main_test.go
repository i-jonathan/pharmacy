package config

import (
	"os"
	"testing"
)

// TestMain gives the session tests a cookie key; settings are no longer built in (T-028).
func TestMain(m *testing.M) {
	Conf = &Config{SessionSecret: "test-only-session-secret-0123456789"}
	os.Exit(m.Run())
}
