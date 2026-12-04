package task

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateRoundTripAndNextID(t *testing.T) {
	root := t.TempDir()
	goal := "Fix auth token refresh\nMore detail"
	first, err := Create(root, goal, []string{"LocalDev"}, "agent-0123abcd", "local", "http://localhost:8080/v1")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != "TASK-001" || first.Status != StatusPending {
		t.Fatalf("id/status = %s %s", first.ID, first.Status)
	}
	if first.Title != "Fix auth token refresh" {
		t.Fatalf("title = %q", first.Title)
	}
	loaded, err := Load(first.Path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Goal != goal || len(loaded.Todos) != 1 || loaded.Todos[0].Done || loaded.Todos[0].Text != "Fix auth token refresh" {
		t.Fatalf("parsed goal/todos = %#v", loaded)
	}
	if err := loaded.SetProgress(StatusInProgress, []Todo{{Text: "Investigated", Done: true}, {Text: "Add retry", Done: false}}); err != nil {
		t.Fatal(err)
	}
	again, err := Load(first.Path)
	if err != nil {
		t.Fatal(err)
	}
	if again.Status != StatusInProgress || !again.Todos[0].Done || again.Todos[1].Done {
		t.Fatalf("progress = %#v", again)
	}
	second, err := Create(root, "next", []string{"ReadOnly"}, "agent-ffffffff", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != "TASK-002" {
		t.Fatalf("second id = %s", second.ID)
	}
}

func TestRejectsEmptyGoalAndBadStatus(t *testing.T) {
	root := t.TempDir()
	if _, err := Create(root, "  ", []string{"LocalDev"}, "agent-0123abcd", "", ""); err == nil {
		t.Fatal("expected empty goal error")
	}
	path := filepath.Join(root, "bad.md")
	body := "---\nid: TASK-001\ntitle: t\nstatus: nope\nagent: a\ncreated: 2026-12-04\ntraits: [LocalDev]\n---\n\n## Goal\nx\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "unknown status") {
		t.Fatalf("err = %v", err)
	}
}

func TestTitleTruncatesRunes(t *testing.T) {
	goal := strings.Repeat("á", 90)
	if got := titleFromGoal(goal); len([]rune(got)) != 80 {
		t.Fatalf("len = %d", len([]rune(got)))
	}
}
