package agent

import (
	"path/filepath"
	"strings"
)

// resolveWithin reports whether path, after resolving symlinks, stays inside root.
func resolveWithin(root, path string) (string, bool) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false
	}
	if realPath == realRoot {
		return realPath, true
	}
	return realPath, strings.HasPrefix(realPath, realRoot+string(filepath.Separator))
}

// skipSearchDir reports directories that should not be searched recursively.
func skipSearchDir(path string) bool {
	base := filepath.Base(path)
	if base == ".git" {
		return true
	}
	return strings.Contains(filepath.ToSlash(path), "/.ctrl84/worktrees/")
}
