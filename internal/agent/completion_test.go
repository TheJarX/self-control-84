package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thejarx/self-control-84/internal/effort"
	"github.com/thejarx/self-control-84/internal/model"
	"github.com/thejarx/self-control-84/internal/plan"
	"github.com/thejarx/self-control-84/internal/project"
	"github.com/thejarx/self-control-84/internal/redact"
	"github.com/thejarx/self-control-84/internal/task"
)

func TestCompletionReportKeepsTaskCode(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	info, err := effort.Create(root, "Fix login")
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.WritePath(effort.PlanPath(root, info.ID), "# Plan\n\n## Goals\n- Ship login\n"); err != nil {
		t.Fatal(err)
	}
	summary := "Shipped login.\n\n```go\n" + fencedLines(40, func(i int) string {
		return fmt.Sprintf("summary-line-%d", i)
	}) + "```\n"
	tf, err := task.CreateIn(effort.TasksDir(root, info.ID), info.ID, "Ship login", []string{"LocalDev"}, "agent-1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	tf.Status = task.StatusDone
	tf.Summary = summary
	if err := tf.Write(); err != nil {
		t.Fatal(err)
	}
	report := "What changed\n\n```go\n" + fencedLines(30, func(i int) string {
		return fmt.Sprintf("report-line-%d", i)
	}) + "```\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		msg := map[string]any{"role": "assistant", "content": report}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
	}))
	defer srv.Close()
	err = GenerateCompletion(context.Background(), nil, root, info.ID, "orch-abcdef01", model.New(srv.URL, "", "local"), redact.FromProcess())
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(effort.Dir(root, info.ID), completionFile))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, needle := range []string{"summary-line-0", "summary-line-39", "report-line-0", "report-line-29"} {
		if !strings.Contains(got, needle) {
			t.Fatalf("missing %s\n%s", needle, got)
		}
	}
	if strings.Contains(got, chatCodeOmitted) || strings.Contains(got, "(omitted") {
		t.Fatalf("completion report was shortened:\n%s", got)
	}
}
