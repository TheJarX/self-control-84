package diff

import (
	"strings"
	"testing"
)

func TestTextDiffAndCap(t *testing.T) {
	got := Text("main.go", "a\nb\n", "a\nc\n")
	if !strings.Contains(got.Body, "--- main.go") || !strings.Contains(got.Body, "+c") || !strings.Contains(got.Body, "-b") {
		t.Fatalf("%q", got.Body)
	}
	if strings.Contains(got.Body, "\x1b") {
		t.Fatal("diff contains ANSI")
	}
	if !strings.HasPrefix(got.Summary, "main.go  +") {
		t.Fatalf("summary %q", got.Summary)
	}
	var b strings.Builder
	for i := 0; i < 250; i++ {
		b.WriteString("+line\n")
	}
	capped := capLines(b.String(), 200)
	if strings.Count(capped, "\n") < 200 || !strings.Contains(capped, "[diff truncated]") {
		t.Fatalf("cap failed: %d newlines", strings.Count(capped, "\n"))
	}
}

func TestBinary(t *testing.T) {
	if !IsBinary([]byte{'a', 0, 'b'}) {
		t.Fatal("expected binary")
	}
	got := Binary("data.bin", 3)
	if got.Body != "binary file data.bin, 3 bytes" {
		t.Fatalf("%q", got.Body)
	}
}
