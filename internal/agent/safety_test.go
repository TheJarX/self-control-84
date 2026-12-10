package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thejarx/self-control-84/internal/model"
	"github.com/thejarx/self-control-84/internal/permissions"
	"github.com/thejarx/self-control-84/internal/redact"
	"github.com/thejarx/self-control-84/internal/task"
)

func TestUpdateTaskRejectsTerminalStatus(t *testing.T) {
	root := t.TempDir()
	tf, err := task.Create(root, "Do work", []string{"LocalDev"}, "agent-test0001", "", "")
	if err != nil {
		t.Fatal(err)
	}
	tf.Status = task.StatusInProgress
	if err := tf.Write(); err != nil {
		t.Fatal(err)
	}
	a := &runner{task: tf}
	for _, status := range []string{task.StatusDone, task.StatusFailed, task.StatusBlocked} {
		raw, _ := json.Marshal(map[string]any{"status": status})
		out := a.updateTask(string(raw))
		if out != "error: status "+status+" is owned by ctrl84" {
			t.Fatalf("status %s: out %q", status, out)
		}
	}
	got, err := task.Load(tf.Path)
	if err != nil || got.Status != task.StatusInProgress {
		t.Fatalf("task status %s err %v", got.Status, err)
	}
}

func TestWriteFileDeniesCtrl84Metadata(t *testing.T) {
	root := t.TempDir()
	a := &runner{work: root, red: redact.FromProcess()}
	raw, _ := json.Marshal(map[string]string{"path": ".ctrl84/config.yaml", "content": "default_traits: []\n"})
	if out := a.writeFile(nil, string(raw)); out != "denied" {
		t.Fatalf("write .ctrl84/config.yaml returned %q", out)
	}
	if _, err := os.Stat(filepath.Join(root, ".ctrl84", "config.yaml")); !os.IsNotExist(err) {
		t.Fatalf("config was created: %v", err)
	}
}

func TestSearchRejectsSymlinksOutsideTheProject(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("needle outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "inside.txt"), []byte("needle inside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "outside.txt")); err != nil {
		t.Fatal(err)
	}
	got := searchProject(root, root, "needle")
	if !strings.Contains(got, "inside.txt") {
		t.Fatalf("inside file missing: %q", got)
	}
	if strings.Contains(got, "outside.txt") || strings.Contains(got, "outside") {
		t.Fatalf("symlink leaked: %q", got)
	}
}

func TestApplySnippetReplacesOneMatch(t *testing.T) {
	got, err := applySnippet("alpha beta gamma", "beta", "BETA")
	if err != nil || got != "alpha BETA gamma" {
		t.Fatalf("got %q err %v", got, err)
	}
	if _, err := applySnippet("alpha beta beta", "beta", "BETA"); err == nil {
		t.Fatal("expected multiple matches to fail")
	}
	if _, err := applySnippet("alpha", "beta", "BETA"); err == nil {
		t.Fatal("expected a miss to fail")
	}
}

func TestLongReadPointsAtSearch(t *testing.T) {
	root := t.TempDir()
	var b strings.Builder
	for i := 0; i < maxWholeReadLines+5; i++ {
		fmt.Fprintf(&b, "line %d sentinel\n", i)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	a := testWriter(t, root)
	raw, _ := json.Marshal(map[string]string{"path": "main.go"})
	out := a.readFile(context.Background(), string(raw))
	if strings.Contains(out, "sentinel") || !strings.Contains(out, "search") {
		t.Fatalf("out %q", out)
	}
	short := "package main\nfunc main() {}\n"
	if err := os.WriteFile(filepath.Join(root, "small.go"), []byte(short), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(map[string]string{"path": "small.go"})
	out = a.readFile(context.Background(), string(raw))
	if out != short {
		t.Fatalf("short read %q", out)
	}
}

func TestWriteFileReplacesOneSnippet(t *testing.T) {
	root := t.TempDir()
	body := "keep\nold value\nkeep\n"
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	a := testWriter(t, root)
	raw, _ := json.Marshal(map[string]string{"path": "main.go", "content": "ignored", "old": "old value", "new": "new value"})
	out := a.writeFile(context.Background(), string(raw))
	if !strings.HasPrefix(out, "wrote ") {
		t.Fatal(out)
	}
	got, err := os.ReadFile(filepath.Join(root, "main.go"))
	if err != nil || string(got) != "keep\nnew value\nkeep\n" {
		t.Fatalf("file %q err %v", got, err)
	}
}

func testWriter(t *testing.T, root string) *runner {
	t.Helper()
	eng, err := permissions.Load(permissions.DefaultYAML())
	if err != nil {
		t.Fatal(err)
	}
	return &runner{
		work: root, project: root, session: "sess", traits: []string{"LocalDev"},
		engine: eng, store: openStore(t), red: redact.FromProcess(),
	}
}

func TestStartBuildIsNotAModelTool(t *testing.T) {
	st := openStore(t)
	o := &orchestrator{id: "orch-test0001", store: st}
	out, err := o.execTool(nil, model.ToolCall{Function: model.FunctionCall{Name: "start_build"}})
	if err != nil {
		t.Fatal(err)
	}
	if out != "error: unknown tool start_build" {
		t.Fatalf("start_build out %q", out)
	}
}
