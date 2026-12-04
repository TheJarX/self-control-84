package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// RenderMarkdown draws headings, lists, emphasis, inline code, and fenced code.
// The stored transcript stays the original Markdown.
func RenderMarkdown(src string, width int) string {
	if width < 8 {
		width = 8
	}
	var b strings.Builder
	inCode := false
	var fence strings.Builder
	for _, line := range strings.Split(src, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") {
			if inCode {
				b.WriteString(renderFence(fence.String(), codeStyle))
				fence.Reset()
				inCode = false
			} else {
				inCode = true
			}
			continue
		}
		if inCode {
			fence.WriteString(line)
			fence.WriteByte('\n')
			continue
		}
		if heading, ok := headingText(line); ok {
			b.WriteString(titleStyle.Render(renderInline(heading)))
			b.WriteByte('\n')
			continue
		}
		if strings.HasPrefix(trim, "- ") || strings.HasPrefix(trim, "* ") {
			b.WriteString(wrapPlain("  • "+renderInline(strings.TrimSpace(trim[2:])), width))
			b.WriteByte('\n')
			continue
		}
		if trim == "" {
			b.WriteByte('\n')
			continue
		}
		b.WriteString(wrapPlain(renderInline(line), width))
		b.WriteByte('\n')
	}
	if inCode {
		b.WriteString(renderFence(fence.String(), codeStyle))
	}
	return strings.TrimRight(b.String(), "\n")
}

var (
	codeStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	boldStyle = lipgloss.NewStyle().Bold(true)
	emStyle   = lipgloss.NewStyle().Italic(true)
)

func renderInline(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		switch {
		case s[i] == '`':
			end := strings.IndexByte(s[i+1:], '`')
			if end <= 0 {
				b.WriteByte(s[i])
				i++
				continue
			}
			b.WriteString(codeStyle.Render(s[i+1 : i+1+end]))
			i += end + 2
		case strings.HasPrefix(s[i:], "**"), strings.HasPrefix(s[i:], "__"):
			mark := s[i : i+2]
			end := strings.Index(s[i+2:], mark)
			if end <= 0 {
				b.WriteString(mark)
				i += 2
				continue
			}
			b.WriteString(boldStyle.Render(renderInline(s[i+2 : i+2+end])))
			i += end + 4
		case s[i] == '*' || s[i] == '_':
			mark := s[i]
			end := strings.IndexByte(s[i+1:], mark)
			if end <= 0 {
				b.WriteByte(s[i])
				i++
				continue
			}
			b.WriteString(emStyle.Render(renderInline(s[i+1 : i+1+end])))
			i += end + 2
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}

func headingText(line string) (string, bool) {
	n := 0
	for n < len(line) && line[n] == '#' {
		n++
	}
	if n == 0 || n > 6 {
		return "", false
	}
	if n < len(line) && line[n] != ' ' {
		return "", false
	}
	return strings.TrimSpace(line[n:]), true
}

func renderFence(body string, style lipgloss.Style) string {
	body = strings.TrimRight(body, "\n")
	if body == "" {
		return ""
	}
	var b strings.Builder
	for _, line := range strings.Split(body, "\n") {
		b.WriteString(style.Render("  " + line))
		b.WriteByte('\n')
	}
	return b.String()
}

func wrapPlain(s string, width int) string {
	if width < 1 {
		width = 1
	}
	return lipgloss.NewStyle().Width(width).Render(s)
}
