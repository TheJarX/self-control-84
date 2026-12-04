package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thejarx/self-control-84/internal/redact"
)

func TestWritePreviewIsARedactedDiff(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	token := "ghp_" + strings.Repeat("a", 24)
	body := writePreview(path, "new "+token+"\n")
	out := redact.New(nil).Scrub(body)
	if strings.Contains(out, "ghp_") || !strings.Contains(out, "--- main.go") || !strings.Contains(out, "+new") {
		t.Fatalf("%s", out)
	}
	if strings.Contains(out, "\x1b") {
		t.Fatal("preview contains ANSI")
	}
}
