package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/thejarx/self-control-84/internal/agent"
	"github.com/thejarx/self-control-84/internal/project"
	"github.com/thejarx/self-control-84/internal/store"
	"github.com/thejarx/self-control-84/internal/task"
	"gopkg.in/yaml.v3"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && (os.Args[1] == "agent" || os.Args[1] == "orchestrator") {
		os.Exit(run(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func TestAgentSubprocessFinishes(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := json.Marshal(map[string]any{"summary": "from child"})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{
				"role": "assistant",
				"tool_calls": []any{map[string]any{
					"id": "c1", "type": "function",
					"function": map[string]any{"name": "finish", "arguments": string(raw)},
				}},
			}}},
		})
	}))
	defer srv.Close()
	g, err := project.LoadGlobal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	g.Model.BaseURL = srv.URL
	g.Model.Name = "local"
	b, err := yaml.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "config.yaml"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	tf, err := task.Create(root, "finish quickly", []string{"LocalDev"}, "agent-abcdef01", "", "")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(cfg, "state.db")
	cmd, err := agent.Start(agent.Options{
		TaskPath: tf.Path, SessionID: "sess-child", DBPath: dbPath, ConfigDir: cfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		t.Fatal("agent subprocess timed out")
	}
	got, err := task.Load(tf.Path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != task.StatusDone || got.Summary != "from child" {
		t.Fatalf("%+v", got)
	}
}

func TestOrchestratorSubprocessReplies(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{
				"role": "assistant", "content": "from orchestrator",
			}}},
		})
	}))
	defer srv.Close()
	g, err := project.LoadGlobal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	g.Model.BaseURL = srv.URL
	g.Model.Name = "local"
	b, err := yaml.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "config.yaml"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(cfg, "state.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.AddChat(root, "sess-orch", "user", "hello"); err != nil {
		t.Fatal(err)
	}
	cmd, err := agent.StartOrchestrator(root, "sess-orch", dbPath, cfg, "orch-subprocess", "")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		log, err := st.ChatLog(root, 20)
		if err == nil {
			for _, line := range log {
				if line.Role == "orchestrator" && line.Body == "from orchestrator" {
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
					return
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	t.Fatal("orchestrator subprocess did not reply")
}
