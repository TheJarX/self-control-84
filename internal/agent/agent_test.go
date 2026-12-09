package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/thejarx/self-control-84/internal/model"
	"github.com/thejarx/self-control-84/internal/project"
	"github.com/thejarx/self-control-84/internal/store"
	"github.com/thejarx/self-control-84/internal/task"
)

func TestLoopApprovesThenFinishes(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	tf, err := task.Create(root, "Say hello", []string{"LocalDev"}, "agent-abcdef01", "", "")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		var args any
		var name string
		switch n {
		case 1:
			name = "run_command"
			args = map[string]any{"argv": []string{"git", "status", "--short"}}
		case 2:
			name = "run_command"
			args = map[string]any{"argv": []string{"echo", "hi"}}
		case 3:
			name = "update_task"
			args = map[string]any{"status": "in_progress", "todos": []map[string]any{{"text": "Echoed", "done": true}}}
		default:
			name = "finish"
			args = map[string]any{"summary": "all done"}
		}
		raw, _ := json.Marshal(args)
		msg := map[string]any{
			"role": "assistant",
			"tool_calls": []map[string]any{{
				"id":   "call",
				"type": "function",
				"function": map[string]any{
					"name":      name,
					"arguments": string(raw),
				},
			}},
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
	}))
	defer srv.Close()

	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	go func() {
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			pending, err := st.Pending()
			if err == nil && len(pending) > 0 {
				if pending[0].Display == "" || pending[0].Payload == "" {
					t.Errorf("request missing display or payload: %+v", pending[0])
				}
				_ = st.Resolve(pending[0].ID, "approved_once")
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = Run(ctx, Options{
		TaskPath:  tf.Path,
		SessionID: "sess-1",
		DBPath:    dbPath,
		ConfigDir: cfg,
		Client:    model.New(srv.URL, "", "local"),
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := task.Load(tf.Path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != task.StatusDone || got.Summary != "all done" || !got.Todos[0].Done {
		t.Fatalf("task = %+v", got)
	}
	agents, err := st.ListAgents(root, 10)
	if err != nil || len(agents) != 1 || agents[0].Status != task.StatusDone {
		t.Fatalf("%v %+v", err, agents)
	}
	summary, ok, err := st.NextUnread(root)
	if err != nil || !ok || summary.Role != "summary" || !strings.Contains(summary.Body, "all done") {
		t.Fatalf("summary %v %+v", err, summary)
	}
}

func TestBashApprovalSurvivesCommandTimeout(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	tf, err := task.Create(root, "Echo once", []string{"LocalDev"}, "agent-timeout1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		var args any
		var name string
		switch n {
		case 1:
			name = "bash"
			timeout := 1
			args = map[string]any{"command": "echo approved-late", "timeout": timeout}
		default:
			name = "finish"
			args = map[string]any{"summary": "echoed"}
		}
		raw, _ := json.Marshal(args)
		msg := map[string]any{
			"role": "assistant",
			"tool_calls": []map[string]any{{
				"id":   "call",
				"type": "function",
				"function": map[string]any{
					"name":      name,
					"arguments": string(raw),
				},
			}},
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
	}))
	defer srv.Close()

	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	go func() {
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			pending, err := st.Pending()
			if err == nil && len(pending) > 0 {
				// wait longer than the bash timeout so the old bug would have abandoned the request
				time.Sleep(1500 * time.Millisecond)
				_ = st.Resolve(pending[0].ID, "approved_once")
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	err = Run(ctx, Options{
		TaskPath:  tf.Path,
		SessionID: "sess-timeout",
		DBPath:    dbPath,
		ConfigDir: cfg,
		Client:    model.New(srv.URL, "", "local"),
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := task.Load(tf.Path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != task.StatusDone {
		t.Fatalf("task = %+v", got)
	}
	logs, err := st.Logs("agent-timeout1", 20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range logs {
		if strings.Contains(l.Body, "approved-late") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected command output in logs: %+v", logs)
	}
	pending, err := st.Pending()
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending left: %v %+v", err, pending)
	}
}
