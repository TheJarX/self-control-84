// Package plan reads the goals in a project's plan.md.
package plan

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/thejarx/self-control-84/internal/paths"
)

// Doc is the parsed plan file.
type Doc struct {
	Goals      []string
	Body       string
	Structured bool
}

// Load reads .ctrl84/plan.md.
func Load(projectRoot string) (Doc, error) {
	return LoadPath(filepath.Join(projectRoot, paths.ProjectMeta, "plan.md"))
}

// LoadPath reads one plan file.
func LoadPath(path string) (Doc, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Doc{}, err
	}
	return ParseBody(string(b)), nil
}

// ParseBody parses plan markdown without touching the filesystem.
func ParseBody(markdown string) Doc {
	goals, ok := goalsSection(markdown)
	return Doc{Goals: goals, Body: markdown, Structured: ok}
}

// Write replaces .ctrl84/plan.md.
func Write(projectRoot, markdown string) error {
	return WritePath(filepath.Join(projectRoot, paths.ProjectMeta, "plan.md"), markdown)
}

// WritePath replaces one plan file atomically.
func WritePath(path, markdown string) error {
	if !strings.HasSuffix(markdown, "\n") {
		markdown += "\n"
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".plan-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() {
		_ = os.Remove(name)
	}()
	if _, err := tmp.WriteString(markdown); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o644); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func goalsSection(body string) ([]string, bool) {
	const header = "## Goals"
	idx := strings.Index(body, header)
	if idx < 0 {
		return nil, false
	}
	rest := body[idx+len(header):]
	rest = strings.TrimPrefix(rest, "\n")
	if next := strings.Index(rest, "\n## "); next >= 0 {
		rest = rest[:next]
	}
	var goals []string
	for _, line := range strings.Split(rest, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "- ") {
			goal := strings.TrimSpace(line[2:])
			// Strip optional checkbox markers like "- [ ]" or "- [x]".
			if strings.HasPrefix(goal, "[") && strings.Contains(goal, "] ") {
				if idx := strings.Index(goal, "] "); idx >= 0 {
					goal = strings.TrimSpace(goal[idx+2:])
				}
			}
			goals = append(goals, goal)
		}
	}
	return goals, true
}
