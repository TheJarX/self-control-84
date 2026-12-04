package agent

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/thejarx/self-control-84/internal/effort"
	"github.com/thejarx/self-control-84/internal/paths"
)

// PrepareEffortWorktree creates branch ctrl84/<id> from HEAD and checks it out
// under .ctrl84/worktrees/<id>. A worktree that already exists is reused.
// An existing branch is attached without -b.
// When the directory has no commit, inPlace is true and dest is the project root.
func PrepareEffortWorktree(projectRoot, effortID string) (dest string, inPlace bool, err error) {
	dest = effort.WorktreePath(projectRoot, effortID)
	if st, statErr := os.Stat(dest); statErr == nil && st.IsDir() {
		return dest, false, nil
	}
	if !gitHead(projectRoot) {
		return projectRoot, true, nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", false, err
	}
	branch := effort.Branch(effortID)
	var cmd *exec.Cmd
	if gitLocalBranch(projectRoot, branch) {
		cmd = exec.Command("git", "worktree", "add", dest, branch)
	} else {
		cmd = exec.Command("git", "worktree", "add", "-b", branch, dest, "HEAD")
	}
	cmd.Dir = projectRoot
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return "", false, fmt.Errorf("git worktree add: %s", msg)
	}
	return dest, false, nil
}

func gitHead(root string) bool {
	cmd := exec.Command("git", "rev-parse", "--verify", "HEAD")
	cmd.Dir = root
	return cmd.Run() == nil
}

func gitLocalBranch(root, name string) bool {
	cmd := exec.Command("git", "show-ref", "--verify", "--quiet", "refs/heads/"+name)
	cmd.Dir = root
	return cmd.Run() == nil
}

// PrepareWorkRoot returns the directory file tools and commands should use.
// When enabled is false, that directory is the project root.
func PrepareWorkRoot(projectRoot, taskID string, enabled bool) (string, error) {
	if !enabled {
		return projectRoot, nil
	}
	dest := filepath.Join(projectRoot, paths.ProjectMeta, "worktrees", taskID)
	cmd := exec.Command("git", "worktree", "add", dest, "HEAD")
	cmd.Dir = projectRoot
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git worktree add: %s", msg)
	}
	return dest, nil
}
