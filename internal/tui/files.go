package tui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func projectFiles(root, query string) []string {
	query = strings.ToLower(query)
	var out []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" || rel == ".ctrl84/worktrees" {
				return filepath.SkipDir
			}
			return nil
		}
		if query != "" && !strings.Contains(strings.ToLower(rel), query) {
			return nil
		}
		out = append(out, rel)
		return nil
	})
	sort.Strings(out)
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}

func mentionQuery(input string) (string, bool) {
	if input == "" {
		return "", false
	}
	tok := input
	if i := strings.LastIndexAny(input, " \t\n"); i >= 0 {
		tok = input[i+1:]
	}
	if !strings.HasPrefix(tok, "@") {
		return "", false
	}
	return tok[1:], true
}
