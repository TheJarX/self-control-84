package redact

import (
	"strings"
	"testing"
)

func TestScrubEnvAndShapes(t *testing.T) {
	r := New([]string{
		"PATH=/usr/bin",
		"CTRL84_API_KEY=super-secret-value",
		"HOME=/Users/me",
		"PASSWORD=short",
		"UNRELATED=abcdefghij",
	})
	in := strings.Join([]string{
		"key=super-secret-value",
		"aws AKIAIOSFODNN7EXAMPLE",
		"gh ghp_" + strings.Repeat("a", 20),
		"pat github_pat_" + strings.Repeat("b", 22),
		"slack xoxb-1234567890-abcdef",
		"openai sk-" + strings.Repeat("c", 24),
		"Authorization: Bearer abcdEFGH1234",
		"-----BEGIN RSA PRIVATE KEY-----\nMIIB\n-----END RSA PRIVATE KEY-----",
		"plain text stays",
	}, "\n")
	out := r.Scrub(in)
	for _, leak := range []string{
		"super-secret-value",
		"AKIAIOSFODNN7EXAMPLE",
		"ghp_",
		"github_pat_",
		"xoxb-",
		"sk-",
		"abcdEFGH1234",
		"MIIB",
	} {
		if strings.Contains(out, leak) {
			t.Errorf("still contains %s\n%s", leak, out)
		}
	}
	if !strings.Contains(out, "plain text stays") {
		t.Fatalf("lost plain text: %s", out)
	}
	if !strings.Contains(out, "[REDACTED]") {
		t.Fatal("expected redaction marker")
	}
}

func TestShortEnvValuesStay(t *testing.T) {
	r := New([]string{"TOKEN=short"})
	if got := r.Scrub("short"); got != "short" {
		t.Fatalf("got %q", got)
	}
}
