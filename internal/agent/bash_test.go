package agent

import (
	"testing"
	"time"

	"github.com/thejarx/self-control-84/internal/permissions"
)

func TestClassifyBashSimpleAndShell(t *testing.T) {
	argv, shell, err := ClassifyBash("git status")
	if err != nil || shell || len(argv) != 2 || argv[0] != "git" || argv[1] != "status" {
		t.Fatalf("argv %v shell %v err %v", argv, shell, err)
	}
	eng, err := permissions.Load(permissions.DefaultYAML())
	if err != nil {
		t.Fatal(err)
	}
	d, err := eng.Evaluate(permissions.Input{
		Project: t.TempDir(), Traits: []string{"LocalDev"}, Op: "command", Argv: argv,
	})
	if err != nil || d.Effect != permissions.Allow {
		t.Fatalf("decision %+v %v", d, err)
	}
	_, shell, err = ClassifyBash("echo hi | wc")
	if err != nil || !shell {
		t.Fatalf("shell %v err %v", shell, err)
	}
	if !ShellDestructive("git push --force origin main") {
		t.Fatal("expected a force push to be destructive")
	}
	if !ShellDestructive("echo hi | wc") {
		t.Fatal("shell syntax always needs the destructive confirmation")
	}
}

func TestBashTimeoutBounds(t *testing.T) {
	got, err := BashTimeout(nil)
	if err != nil || got != 30*time.Second {
		t.Fatalf("default %s %v", got, err)
	}
	zero := 0
	if _, err := BashTimeout(&zero); err == nil {
		t.Fatal("expected 0 to be rejected")
	}
	high := 121
	if _, err := BashTimeout(&high); err == nil {
		t.Fatal("expected 121 to be rejected")
	}
	ok := 10
	got, err = BashTimeout(&ok)
	if err != nil || got != 10*time.Second {
		t.Fatalf("%s %v", got, err)
	}
}
