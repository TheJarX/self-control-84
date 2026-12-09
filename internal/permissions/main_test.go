package permissions

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// fixture repos must not inherit the machine's commit.gpgsign or signing key
	_ = os.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	_ = os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	_ = os.Setenv("GIT_AUTHOR_NAME", "ctrl84")
	_ = os.Setenv("GIT_AUTHOR_EMAIL", "ctrl84@example.com")
	_ = os.Setenv("GIT_COMMITTER_NAME", "ctrl84")
	_ = os.Setenv("GIT_COMMITTER_EMAIL", "ctrl84@example.com")
	os.Exit(m.Run())
}
