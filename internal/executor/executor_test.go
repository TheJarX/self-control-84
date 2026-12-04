package executor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thejarx/self-control-84/internal/permissions"
	"github.com/thejarx/self-control-84/internal/redact"
)

func TestDeniedCommandDoesNotRun(t *testing.T) {
	eng, err := permissions.Load(permissions.DefaultYAML())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	target := filepath.Join(root, "touched")
	ex := &Executor{Engine: eng, Redact: redact.New(nil)}
	res, err := ex.Run(context.Background(), root, []string{"ReadOnly"}, nil, []string{"touch", target})
	if err != nil {
		t.Fatal(err)
	}
	if res.Ran || !res.NeedApproval {
		t.Fatalf("%+v", res)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("touch ran")
	}
}

func TestAllowedCommandRunsAndRedacts(t *testing.T) {
	eng, err := permissions.Load(permissions.DefaultYAML())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	ex := &Executor{Engine: eng, Redact: redact.New(nil)}
	res, err := ex.Run(context.Background(), root, []string{"LocalDev"}, nil, []string{"git", "status", "--short"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Ran {
		t.Fatalf("expected git status to run: %+v", res)
	}
	token := "ghp_" + strings.Repeat("a", 24)
	stdout, _, _, err := ex.Execute(context.Background(), root, []string{"echo", token})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout, "ghp_") || !strings.Contains(stdout, "[REDACTED]") {
		t.Fatalf("stdout = %q", stdout)
	}
}
