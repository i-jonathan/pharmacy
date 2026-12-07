package controller

import (
	"os"
	"testing"

	"pharmacy/config"
)

// TestMain gives the session and CSRF code cookie keys; settings are no longer built in (T-028).
func TestMain(m *testing.M) {
	config.Conf = &config.Config{
		SessionSecret: "test-only-session-secret-0123456789",
		CSRFKey:       "test-only-csrf-key",
	}
	os.Exit(m.Run())
}
