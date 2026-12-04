// Package diff builds plain unified diffs for approval previews.
package diff

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/aymanbagabas/go-udiff"
)

const maxLines = 200

// Preview is a one-line summary plus a unified diff body.
type Preview struct {
	Summary string
	Body    string
}

// Text diffs before and after. The body is summary, a newline, and at most 200 diff lines.
func Text(name, before, after string) Preview {
	unified := udiff.Unified(name, name, before, after)
	add, del := countChanges(unified)
	summary := fmt.Sprintf("%s  +%d -%d", name, add, del)
	if unified == "" {
		summary = name + "  no changes"
		return Preview{Summary: summary, Body: summary}
	}
	return Preview{Summary: summary, Body: summary + "\n" + capLines(unified, maxLines)}
}

// Binary is the preview used when a file contains a NUL byte.
func Binary(name string, n int) Preview {
	line := fmt.Sprintf("binary file %s, %d bytes", name, n)
	return Preview{Summary: line, Body: line}
}

// IsBinary reports whether b contains a NUL.
func IsBinary(b []byte) bool {
	return bytes.Contains(b, []byte{0})
}

func countChanges(unified string) (add, del int) {
	for _, line := range strings.Split(unified, "\n") {
		if strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") {
			continue
		}
		if strings.HasPrefix(line, "+") {
			add++
		} else if strings.HasPrefix(line, "-") {
			del++
		}
	}
	return add, del
}

func capLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(lines[:n], "\n") + "\n[diff truncated]"
}
