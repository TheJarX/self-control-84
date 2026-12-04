package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var mentionToken = regexp.MustCompile(`(?:^|\s)@([^\s]+)`)

// MentionInstruction appends a read_file instruction for @paths that exist.
// It does not include file contents. Missing paths stay as text.
func MentionInstruction(project, body string) string {
	matches := mentionToken.FindAllStringSubmatch(body, -1)
	if len(matches) == 0 {
		return body
	}
	root, err := filepath.Abs(project)
	if err != nil {
		return body
	}
	var paths []string
	seen := map[string]bool{}
	for _, m := range matches {
		rel := filepath.Clean(filepath.FromSlash(m[1]))
		if rel == "." || rel == "" || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
			continue
		}
		abs := filepath.Join(root, rel)
		if abs != root && !strings.HasPrefix(abs, root+string(filepath.Separator)) {
			continue
		}
		info, err := os.Stat(abs)
		if err != nil || info.IsDir() {
			continue
		}
		slash := filepath.ToSlash(rel)
		if seen[slash] {
			continue
		}
		seen[slash] = true
		paths = append(paths, slash)
	}
	if len(paths) == 0 {
		return body
	}
	var b strings.Builder
	b.WriteString(body)
	b.WriteString("\n\nRead each of these paths with read_file before answering:\n")
	for _, p := range paths {
		b.WriteString(p)
		b.WriteByte('\n')
	}
	return b.String()
}
