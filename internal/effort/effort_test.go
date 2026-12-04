package effort

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSuggestName(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Billing App")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := SuggestName(root, nil); got != "Billing App" {
		t.Fatalf("suggest %q", got)
	}
	if _, err := Create(root, "Billing App"); err != nil {
		t.Fatal(err)
	}
	list, err := List(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := SuggestName(root, list); got != "billing-app-2" {
		t.Fatalf("next %q", got)
	}
	blank := filepath.Join(t.TempDir(), "---")
	if err := os.Mkdir(blank, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := SuggestName(blank, nil); got != "effort" {
		t.Fatalf("blank %q", got)
	}
}
