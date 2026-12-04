package plan

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/thejarx/self-control-84/internal/paths"
)

func TestGoalsAndUnstructuredBody(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, paths.ProjectMeta)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "# Plan\n\n## Goals\n- Ship the dashboard\n- Keep the orchestrator quiet\n\n## Notes\nlater\n"
	if err := os.WriteFile(filepath.Join(dir, "plan.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Structured || len(doc.Goals) != 2 || doc.Goals[0] != "Ship the dashboard" {
		t.Fatalf("%+v", doc)
	}
	if err := os.WriteFile(filepath.Join(dir, "plan.md"), []byte("# Just text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err = Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Structured || len(doc.Goals) != 0 || doc.Body == "" {
		t.Fatalf("%+v", doc)
	}
}
