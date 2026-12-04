package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thejarx/self-control-84/internal/effort"
	"github.com/thejarx/self-control-84/internal/paths"
	"github.com/thejarx/self-control-84/internal/project"
)

func TestPrepareWorkRoot(t *testing.T) {
	root := t.TempDir()
	if err := project.Init(root, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	got, err := PrepareWorkRoot(root, "TASK-001", false)
	if err != nil || got != root {
		t.Fatalf("disabled = %s %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, paths.ProjectMeta, "worktrees")); !os.IsNotExist(err) {
		t.Fatal("worktree dir created while disabled")
	}

	plain := t.TempDir()
	if err := project.Init(plain, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareWorkRoot(plain, "TASK-001", true); err == nil {
		t.Fatal("expected git worktree add to fail outside a repository")
	}

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	repo := gitRepo(t)
	if err := project.Init(repo, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	wt, err := PrepareWorkRoot(repo, "TASK-001", true)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(repo, paths.ProjectMeta, "worktrees", "TASK-001")
	if wt != want {
		t.Fatalf("work root %s", wt)
	}
	if _, err := os.Stat(filepath.Join(wt, "README")); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareEffortWorktree(t *testing.T) {
	plain := t.TempDir()
	dest, inPlace, err := PrepareEffortWorktree(plain, "fix-login")
	if err != nil || !inPlace || dest != plain {
		t.Fatalf("no git %s %v %v", dest, inPlace, err)
	}
	if _, err := os.Stat(effort.WorktreePath(plain, "fix-login")); !os.IsNotExist(err) {
		t.Fatal("worktree created without git")
	}

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	empty := t.TempDir()
	init := exec.Command("git", "init", "-b", "main")
	init.Dir = empty
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("init: %v %s", err, out)
	}
	dest, inPlace, err = PrepareEffortWorktree(empty, "fix-login")
	if err != nil || !inPlace || dest != empty {
		t.Fatalf("no commit %s %v %v", dest, inPlace, err)
	}

	repo := gitRepo(t)
	branch := exec.Command("git", "branch", "ctrl84/fix-login")
	branch.Dir = repo
	if out, err := branch.CombinedOutput(); err != nil {
		t.Fatalf("branch: %v %s", err, out)
	}
	dest, inPlace, err = PrepareEffortWorktree(repo, "fix-login")
	if err != nil || inPlace {
		t.Fatalf("existing branch %s %v %v", dest, inPlace, err)
	}
	head := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
	head.Dir = dest
	out, err := head.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ctrl84/fix-login" {
		t.Fatalf("worktree head %q %v", out, err)
	}
}

func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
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
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README")
	run("commit", "-m", "init")
	return dir
}
