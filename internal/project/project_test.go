package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thejarx/self-control-84/internal/paths"
)

func TestInitIsIdempotentAndRegisters(t *testing.T) {
	root := t.TempDir()
	cfgDir := t.TempDir()
	if err := Init(root, cfgDir); err != nil {
		t.Fatal(err)
	}
	perm := filepath.Join(root, paths.ProjectMeta, "permissions.yaml")
	edited := []byte("capabilities: []\ntraits: {}\ndestructive: []\n")
	if err := os.WriteFile(perm, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Init(root, cfgDir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(perm)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(edited) {
		t.Fatal("init rewrote permissions.yaml")
	}
	g, err := LoadGlobal(cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Projects) != 1 || g.Projects[0] != root {
		t.Fatalf("projects = %#v", g.Projects)
	}
	p, err := LoadProject(root)
	if err != nil {
		t.Fatal(err)
	}
	if p.DefaultTraits[0] != "LocalDev" || p.Agent.MaxTurns != 40 {
		t.Fatalf("%+v", p)
	}
	found, err := FindRoot(filepath.Join(root, paths.ProjectMeta, "tasks"))
	if err != nil || found != root {
		t.Fatalf("root = %s %v", found, err)
	}
	planBody, err := os.ReadFile(filepath.Join(root, paths.ProjectMeta, "plan.md"))
	if err != nil || !strings.Contains(string(planBody), "## Goals") {
		t.Fatalf("plan = %s %v", planBody, err)
	}
	custom := []byte("# Custom\n")
	planPath := filepath.Join(root, paths.ProjectMeta, "plan.md")
	if err := os.WriteFile(planPath, custom, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Init(root, cfgDir); err != nil {
		t.Fatal(err)
	}
	kept, err := os.ReadFile(planPath)
	if err != nil || string(kept) != string(custom) {
		t.Fatalf("plan rewritten: %s", kept)
	}
}

func TestVisibleProjectsPinsRegisteredLaunchDir(t *testing.T) {
	cfg := t.TempDir()
	first := t.TempDir()
	second := t.TempDir()
	if err := Init(first, cfg); err != nil {
		t.Fatal(err)
	}
	if err := Init(second, cfg); err != nil {
		t.Fatal(err)
	}
	unregistered := t.TempDir()
	got, err := VisibleProjects(cfg, unregistered)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != first || got[1] != second {
		t.Fatalf("unregistered launch changed the list: %#v", got)
	}
	got, err = VisibleProjects(cfg, second)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != second || got[1] != first {
		t.Fatalf("pin = %#v", got)
	}
	nested := filepath.Join(second, "nested")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = VisibleProjects(cfg, nested)
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != second {
		t.Fatalf("parent pin = %#v", got)
	}
}

func TestResolveUserPath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ResolveUserPath("~/work", "/tmp")
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(home, "work") {
		t.Fatalf("tilde = %s", got)
	}
	cwd := t.TempDir()
	got, err = ResolveUserPath("proj", cwd)
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(cwd, "proj") {
		t.Fatalf("relative = %s", got)
	}
}

func TestAPIKeyEnvOverridesFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := EnsureConfigDir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CTRL84_API_KEY", "from-env-secret")
	cfg, err := LoadGlobal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Model.APIKey != "from-env-secret" {
		t.Fatalf("key = %q", cfg.Model.APIKey)
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "from-env-secret") {
		t.Fatal("env key was written to disk")
	}
	root := t.TempDir()
	if err := Init(root, dir); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(filepath.Join(dir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "from-env-secret") {
		t.Fatal("init wrote the env key to disk")
	}
}
