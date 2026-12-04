package permissions

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDefaultsLoadAndLocalDevAllows(t *testing.T) {
	e := loadDefault(t)
	root := t.TempDir()
	allow := []Input{
		{Project: root, Traits: []string{"LocalDev"}, Op: "command", Argv: []string{"git", "status"}},
		{Project: root, Traits: []string{"LocalDev"}, Op: "command", Argv: []string{"git", "commit", "-m", "hi"}},
		{Project: root, Traits: []string{"LocalDev"}, Op: "command", Argv: []string{"go", "test", "./..."}},
		{Project: root, Traits: []string{"LocalDev"}, Op: "command", Argv: []string{"make"}},
		{Project: root, Traits: []string{"LocalDev"}, Op: "command", Argv: []string{"make", "test"}},
		{Project: root, Traits: []string{"LocalDev"}, Op: "command", Argv: []string{"npm", "run", "build"}},
		{Project: root, Traits: []string{"ReadOnly"}, Op: "command", Argv: []string{"gh", "pr", "view", "1"}},
		{Project: root, Traits: []string{"PRReviewer"}, Op: "command", Argv: []string{"gh", "pr", "comment", "1", "--body", "ok"}},
		{Project: root, Traits: []string{"LocalDev"}, Op: "write", Path: "main.go"},
		{Project: root, Traits: []string{"ReadOnly"}, Op: "read", Path: "main.go"},
	}
	for _, in := range allow {
		d, err := e.Evaluate(in)
		if err != nil {
			t.Fatalf("%v: %v", in.Argv, err)
		}
		if d.Effect != Allow || d.Destructive {
			t.Fatalf("%v %+v: got %+v", in.Op, in.Argv, d)
		}
	}
}

func TestAsksWhenUngranted(t *testing.T) {
	e := loadDefault(t)
	root := t.TempDir()
	cases := []Input{
		{Project: root, Traits: []string{"LocalDev"}, Op: "command", Argv: []string{"echo", "hi"}},
		{Project: root, Traits: []string{"ReadOnly"}, Op: "command", Argv: []string{"git", "commit", "-m", "x"}},
		{Project: root, Traits: []string{"LocalDev"}, Op: "command", Argv: []string{"git", "branch", "-D", "old"}},
		{Project: root, Traits: []string{"LocalDev"}, Op: "command", Argv: []string{"make", "install"}},
		{Project: root, Traits: []string{"LocalDev"}, Op: "write", Path: ".ctrl84/permissions.yaml"},
		{Project: root, Traits: []string{"LocalDev"}, Op: "write", Path: ".ctrl84/plan.md"},
		{Project: root, Traits: []string{"LocalDev"}, Op: "read", Path: filepath.Join(root, "..", "outside.txt")},
	}
	for _, in := range cases {
		d, err := e.Evaluate(in)
		if err != nil {
			t.Fatal(err)
		}
		if d.Effect != Ask || d.Destructive {
			t.Fatalf("%+v: got %+v", in, d)
		}
		if d.RuleKey == "" {
			t.Fatalf("missing rule key for %+v", in)
		}
	}
}

func TestSessionGrantIsExactAndSkipsDestructive(t *testing.T) {
	e := loadDefault(t)
	root := t.TempDir()
	in := Input{Project: root, Traits: []string{"LocalDev"}, Op: "command", Argv: []string{"echo", "hi"}}
	first, err := e.Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Grants = []string{first.RuleKey}
	second, err := e.Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	if second.Effect != Allow {
		t.Fatalf("session grant did not allow: %+v", second)
	}
	force := Input{Project: root, Traits: []string{"LocalDev"}, Grants: []string{first.RuleKey, "argv:[\"git\",\"push\",\"--force\"]"}, Op: "command", Argv: []string{"git", "push", "--force"}}
	d, err := e.Evaluate(force)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Destructive || d.RuleID != "git_push_force" {
		t.Fatalf("force push: %+v", d)
	}
}

func TestDestructiveArgv(t *testing.T) {
	e := loadDefault(t)
	root := t.TempDir()
	inside := filepath.Join(root, "build")
	cases := []struct {
		argv []string
		id   string
	}{
		{[]string{"git", "push", "--force"}, "git_push_force"},
		{[]string{"git", "push", "--force-with-lease"}, "git_push_force"},
		{[]string{"git", "push", "-uf", "origin", "feature"}, "git_push_force"},
		{[]string{"git", "clean", "-fd"}, "git_clean"},
		{[]string{"git", "clean", "-fdx"}, "git_clean"},
		{[]string{"git", "clean", "-df"}, "git_clean"},
		{[]string{"rm", "-rf", "/tmp/elsewhere"}, "rm_recursive_outside"},
		{[]string{"rm", "-r", filepath.Join(root, "..", "x")}, "rm_recursive_outside"},
		{[]string{"sudo", "ls"}, "sudo"},
		{[]string{"echo", "sudo"}, "sudo"},
		{[]string{"/usr/bin/sudo", "ls"}, "sudo"},
		{[]string{"chmod", "777", "file"}, "chmod_777"},
		{[]string{"chown", "root", "file"}, "chown"},
		{[]string{"npm", "publish"}, "publish"},
		{[]string{"npm", "run", "publish"}, "publish"},
		{[]string{"pnpm", "publish"}, "publish"},
		{[]string{"yarn", "publish"}, "publish"},
		{[]string{"bun", "publish"}, "publish"},
		{[]string{"cargo", "publish"}, "publish"},
		{[]string{"gem", "push", "x.gem"}, "publish"},
		{[]string{"twine", "upload", "dist/*"}, "publish"},
		{[]string{"dotnet", "nuget", "push", "pkg"}, "publish"},
		{[]string{"docker", "volume", "rm", "data"}, "container_remove"},
		{[]string{"docker", "volume", "prune"}, "container_remove"},
		{[]string{"docker", "image", "rm", "app"}, "container_remove"},
		{[]string{"docker", "image", "prune"}, "container_remove"},
		{[]string{"docker", "system", "prune"}, "container_remove"},
		{[]string{"docker", "rmi", "app"}, "container_remove"},
		{[]string{"podman", "volume", "rm", "data"}, "container_remove"},
	}
	for _, tc := range cases {
		d, err := e.Evaluate(Input{Project: root, Traits: []string{"LocalDev"}, Op: "command", Argv: tc.argv})
		if err != nil {
			t.Fatal(err)
		}
		if !d.Destructive || d.RuleID != tc.id {
			t.Fatalf("%v: got %+v", tc.argv, d)
		}
	}
	notDestr := [][]string{
		{"git", "clean", "-n"},
		{"git", "clean", "-f"},
		{"rm", "-rf", inside},
		{"chmod", "644", "file"},
		{"docker", "ps"},
		{"npm", "run", "build"},
		{"echo", "hello"},
	}
	for _, argv := range notDestr {
		d, err := e.Evaluate(Input{Project: root, Traits: []string{"LocalDev"}, Op: "command", Argv: argv})
		if err != nil {
			t.Fatal(err)
		}
		if d.Destructive {
			t.Fatalf("%v unexpectedly destructive (%s)", argv, d.RuleID)
		}
	}
}

func TestGitPushAndResetUseTheRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	e := loadDefault(t)
	root := gitRepo(t, "main")
	runGit(t, root, "remote", "add", "origin", "https://example.com/repo.git")

	onMain := func(argv []string, id string) {
		t.Helper()
		d, err := e.Evaluate(Input{Project: root, Traits: []string{"LocalDev"}, Op: "command", Argv: argv})
		if err != nil {
			t.Fatal(err)
		}
		if !d.Destructive || d.RuleID != id {
			t.Fatalf("%v: got %+v", argv, d)
		}
	}
	onMain([]string{"git", "push"}, "git_push_current_protected")
	onMain([]string{"git", "push", "origin"}, "git_push_current_protected")
	onMain([]string{"git", "push", "origin", "main"}, "git_push_protected")
	onMain([]string{"git", "push", "origin", "HEAD"}, "git_push_protected")
	onMain([]string{"git", "push", "origin", "release/1.2"}, "git_push_protected")
	onMain([]string{"git", "push", "https://example.com/repo.git", "master"}, "git_push_protected")

	feature := gitRepo(t, "feature")
	d, err := e.Evaluate(Input{Project: feature, Traits: []string{"LocalDev"}, Op: "command", Argv: []string{"git", "push"}})
	if err != nil {
		t.Fatal(err)
	}
	if d.Destructive {
		t.Fatalf("push on feature: %+v", d)
	}
	d, err = e.Evaluate(Input{Project: feature, Traits: []string{"LocalDev"}, Op: "command", Argv: []string{"git", "reset", "--hard"}})
	if err != nil {
		t.Fatal(err)
	}
	if d.Destructive {
		t.Fatalf("reset without upstream: %+v", d)
	}

	withUp := gitRepo(t, "main")
	bare := t.TempDir()
	runGit(t, bare, "init", "--bare")
	runGit(t, withUp, "remote", "add", "origin", bare)
	runGit(t, withUp, "push", "origin", "main")
	runGit(t, withUp, "branch", "--set-upstream-to=origin/main")
	d, err = e.Evaluate(Input{Project: withUp, Traits: []string{"LocalDev"}, Op: "command", Argv: []string{"git", "reset", "--hard"}})
	if err != nil {
		t.Fatal(err)
	}
	if !d.Destructive || d.RuleID != "git_reset_hard_upstream" {
		t.Fatalf("reset with upstream: %+v", d)
	}
}

func TestGrantAllowsExactCommandAndNotForcePush(t *testing.T) {
	e := loadDefault(t)
	root := t.TempDir()
	in := Input{Project: root, Traits: []string{"LocalDev"}, Op: "command", Argv: []string{"echo", "hi"}}
	first, err := e.Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Grants = []string{first.RuleKey}
	second, err := e.Evaluate(in)
	if err != nil || second.Effect != Allow {
		t.Fatalf("%v %+v", err, second)
	}
	force, err := e.Evaluate(Input{Project: root, Traits: []string{"LocalDev"}, Grants: in.Grants, Op: "command", Argv: []string{"git", "push", "--force"}})
	if err != nil || !force.Destructive {
		t.Fatalf("%v %+v", err, force)
	}
}

func TestCustomDestructiveRule(t *testing.T) {
	e, err := Load([]byte(`
capabilities:
  - id: echo
    argv_exact: [echo]
    confirm: never
traits:
  ReadOnly:
    capabilities: [echo]
destructive:
  - id: custom_tool
    argv_prefix: [echo, danger]
`))
	if err != nil {
		t.Fatal(err)
	}
	d, err := e.Evaluate(Input{Project: t.TempDir(), Traits: []string{"ReadOnly"}, Op: "command", Argv: []string{"echo", "danger"}})
	if err != nil {
		t.Fatal(err)
	}
	if !d.Destructive || d.RuleID != "custom_tool" {
		t.Fatalf("%+v", d)
	}
}

func loadDefault(t *testing.T) *Engine {
	t.Helper()
	e, err := Load(DefaultYAML())
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func gitRepo(t *testing.T, branch string) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", branch)
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "README")
	runGit(t, dir, "commit", "-m", "init")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=ctrl84",
		"GIT_AUTHOR_EMAIL=ctrl84@example.com",
		"GIT_COMMITTER_NAME=ctrl84",
		"GIT_COMMITTER_EMAIL=ctrl84@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
