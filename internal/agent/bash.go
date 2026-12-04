package agent

import (
	"fmt"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

// ClassifyBash splits a simple command into argv.
// shell is true when the command needs a shell and must be asked, not allowed by a trait.
func ClassifyBash(command string) (argv []string, shell bool, err error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, false, fmt.Errorf("command is empty")
	}
	return splitBash(command)
}

// BashTimeout returns the run limit. A nil seconds value means 30.
// Values below 1 or above 120 are rejected.
func BashTimeout(seconds *int) (time.Duration, error) {
	n := 30
	if seconds != nil {
		n = *seconds
	}
	if n < 1 || n > 120 {
		return 0, fmt.Errorf("timeout must be from 1 to 120")
	}
	return time.Duration(n) * time.Second, nil
}

// ShellArgv is the process used to run a shell command.
func ShellArgv(command string) []string {
	if _, err := exec.LookPath("bash"); err == nil {
		return []string{"bash", "-c", command}
	}
	return []string{"sh", "-c", command}
}

// ShellDestructive reports whether a shell command needs the destructive
// confirmation step. Every command that requires shell syntax is treated as
// destructive until shell parsing reaches parity with the argv engine.
func ShellDestructive(command string) bool {
	if hasShellSyntax(command) {
		return true
	}
	joined := strings.ToLower(strings.Join(strings.Fields(command), " "))
	if strings.Contains(joined, "sudo") || strings.Contains(joined, "chown") || strings.Contains(joined, "chmod 777") {
		return true
	}
	if strings.Contains(joined, "git push") && (strings.Contains(joined, "--force") || strings.Contains(joined, " -f") || strings.HasSuffix(joined, " -f")) {
		return true
	}
	if strings.Contains(joined, "git reset") && strings.Contains(joined, "--hard") {
		return true
	}
	if strings.Contains(joined, "git clean") && (strings.Contains(joined, "-fd") || strings.Contains(joined, "-df")) {
		return true
	}
	for _, pub := range []string{"npm publish", "pnpm publish", "yarn publish", "bun publish", "cargo publish", "gem push", "twine upload", "nuget push"} {
		if strings.Contains(joined, pub) {
			return true
		}
	}
	return false
}

func hasShellSyntax(command string) bool {
	return strings.ContainsAny(command, "|&;<>()$\n`")
}

func splitBash(s string) ([]string, bool, error) {
	var words []string
	var cur strings.Builder
	inSingle, inDouble := false, false
	flush := func() {
		if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inSingle:
			if c == '\'' {
				inSingle = false
				continue
			}
			cur.WriteByte(c)
		case inDouble:
			if c == '\\' && i+1 < len(s) {
				nxt := s[i+1]
				if nxt == '$' || nxt == '`' {
					return nil, true, nil
				}
				if nxt == '"' || nxt == '\\' {
					cur.WriteByte(nxt)
					i++
					continue
				}
			}
			if c == '$' || c == '`' {
				return nil, true, nil
			}
			if c == '"' {
				inDouble = false
				continue
			}
			cur.WriteByte(c)
		case c == '\'':
			inSingle = true
		case c == '"':
			inDouble = true
		case bashMeta(c):
			return nil, true, nil
		case c == ' ' || c == '\t':
			flush()
		case c == '\\' && i+1 < len(s):
			cur.WriteByte(s[i+1])
			i++
		default:
			cur.WriteByte(c)
		}
	}
	if inSingle || inDouble {
		return nil, false, fmt.Errorf("unbalanced quotes")
	}
	flush()
	if len(words) == 0 {
		return nil, false, fmt.Errorf("command is empty")
	}
	return words, false, nil
}

func bashMeta(c byte) bool {
	switch c {
	case '|', '&', ';', '`', '$', '<', '>', '(', ')', '\n':
		return true
	default:
		return unicode.IsControl(rune(c)) && c != '\t'
	}
}
