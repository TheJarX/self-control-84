// Package effort names a bug, feature, or epic inside one repository.
package effort

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/thejarx/self-control-84/internal/paths"
)

const planTemplate = "# Plan\n\n## Goals\n\n## Notes\n"

var idPattern = regexp.MustCompile(`[^a-z0-9]+`)

// Info is one effort directory.
type Info struct {
	ID   string
	Name string
}

// IDFromName builds a directory id from a display name.
func IDFromName(name string) (string, error) {
	id := strings.Trim(idPattern.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-"), "-")
	if id == "" || len(id) > 40 {
		return "", fmt.Errorf("effort name must contain a letter or number")
	}
	return id, nil
}

// Dir is .ctrl84/efforts/<id>.
func Dir(root, id string) string {
	return filepath.Join(root, paths.ProjectMeta, "efforts", id)
}

// PlanPath is the effort plan file.
func PlanPath(root, id string) string {
	return filepath.Join(Dir(root, id), "plan.md")
}

// TasksDir holds the effort's task files.
func TasksDir(root, id string) string {
	return filepath.Join(Dir(root, id), "tasks")
}

// WorktreePath is the shared checkout for every task in the effort.
func WorktreePath(root, id string) string {
	return filepath.Join(root, paths.ProjectMeta, "worktrees", id)
}

// Branch is the git branch agents commit on.
func Branch(id string) string {
	return "ctrl84/" + id
}

// SuggestName is the repository folder name, or that id plus -2, -3, …
// when the id is already an effort.
func SuggestName(root string, existing []Info) string {
	base := filepath.Base(root)
	id, err := IDFromName(base)
	if err != nil {
		base = "effort"
		id = "effort"
	}
	taken := map[string]bool{}
	for _, e := range existing {
		taken[e.ID] = true
	}
	if !taken[id] {
		return base
	}
	for n := 2; n < 1000; n++ {
		cand := fitID(fmt.Sprintf("%s-%d", id, n))
		if !taken[cand] {
			return cand
		}
	}
	return id
}

func fitID(id string) string {
	if len(id) <= 40 {
		return id
	}
	id = strings.Trim(id[:40], "-")
	if id == "" {
		return "effort"
	}
	return id
}

// Create makes an empty effort. It does not create a worktree.
func Create(root, name string) (Info, error) {
	id, err := IDFromName(name)
	if err != nil {
		return Info{}, err
	}
	dir := Dir(root, id)
	if _, err := os.Stat(dir); err == nil {
		return Info{}, fmt.Errorf("effort %s already exists", id)
	}
	if err := os.MkdirAll(TasksDir(root, id), 0o755); err != nil {
		return Info{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "name"), []byte(strings.TrimSpace(name)+"\n"), 0o644); err != nil {
		return Info{}, err
	}
	if err := os.WriteFile(PlanPath(root, id), []byte(planTemplate), 0o644); err != nil {
		return Info{}, err
	}
	return Info{ID: id, Name: strings.TrimSpace(name)}, nil
}

// List reads the efforts in one repository.
func List(root string) ([]Info, error) {
	dir := filepath.Join(root, paths.ProjectMeta, "efforts")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if b, err := os.ReadFile(filepath.Join(dir, e.Name(), "name")); err == nil {
			if s := strings.TrimSpace(string(b)); s != "" {
				name = s
			}
		}
		out = append(out, Info{ID: e.Name(), Name: name})
	}
	return out, nil
}
