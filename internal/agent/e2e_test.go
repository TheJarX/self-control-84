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

	"github.com/thejarx/self-control-84/internal/effort"
	"github.com/thejarx/self-control-84/internal/model"
	"github.com/thejarx/self-control-84/internal/plan"
	"github.com/thejarx/self-control-84/internal/project"
	"github.com/thejarx/self-control-84/internal/store"
	"github.com/thejarx/self-control-84/internal/task"
)

// TestEffortE2E exercises the full flow from effort creation through plan
// discussion, approval, building, and completion using fake model servers.
func TestEffortE2E(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	info, err := effort.Create(root, "Fix login")
	if err != nil {
		t.Fatal(err)
	}

	var orchStep atomic.Int32
	orchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := orchStep.Add(1)
		switch n {
		case 1:
			respondTool(w, "ask_user_question", `{"question":"What auth method?","options":["email+password","OAuth","SMS"]}`)
		case 2:
			respondTool(w, "propose_plan", `{"markdown":"# Plan\n\n## Goals\n- Build login page\n\n## Notes\n"}`)
		case 3:
			respondTool(w, "propose_plan", `{"markdown":"# Plan\n\n## Goals\n- Build login page\n- Add password reset\n\n## Notes\n"}`)
		default:
			respondText(w, "ok")
		}
	}))
	defer orchSrv.Close()

	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	orchID := "orch-e2e-test"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	orchDone := make(chan error, 1)
	go func() {
		orchDone <- RunOrchestrator(ctx, OrchestratorOptions{
			Project: root, SessionID: "sess", DBPath: dbPath, ConfigDir: cfg,
			Client: model.New(orchSrv.URL, "", "local"), ID: orchID, Effort: info.ID,
		})
	}()

	// ---- Phase 1: User requests work, orchestrator asks a question ----
	if _, err := st.AddChatEffort(root, info.ID, "sess", "user", "I need a login page"); err != nil {
		t.Fatal(err)
	}
	var q store.Question
	waitForE2E(t, func() bool {
		q, _, err = st.PendingQuestion(root)
		return err == nil && q.ID != 0
	})
	if q.Question != "What auth method?" || len(q.Options) != 3 {
		t.Fatalf("question = %q options = %v", q.Question, q.Options)
	}

	// ---- Phase 2: User answers, orchestrator proposes a plan ----
	if err := st.ResolveQuestion(q.ID, "answered", "email+password"); err != nil {
		t.Fatal(err)
	}
	var prop1 store.Proposal
	waitForE2E(t, func() bool {
		list, err := st.PendingProposals(effort.Dir(root, info.ID))
		return err == nil && len(list) > 0
	})
	list, _ := st.PendingProposals(effort.Dir(root, info.ID))
	prop1 = list[0]
	if !strings.Contains(prop1.Body, "Build login page") || strings.Contains(prop1.Body, "password reset") {
		t.Fatalf("proposal 1 body = %q", prop1.Body)
	}

	// ---- Phase 3: User denies proposal 1, sends new requirements ----
	if err := st.ResolveProposal(prop1.ID, "denied"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddChatEffort(root, info.ID, "sess", "user", "also add password reset"); err != nil {
		t.Fatal(err)
	}
	var prop2 store.Proposal
	waitForE2E(t, func() bool {
		_, _, err := st.OrchestratorState(orchID)
		if err != nil {
			return false
		}
		list, err := st.PendingProposals(effort.Dir(root, info.ID))
		return err == nil && len(list) > 0 && list[0].ID != prop1.ID && strings.Contains(list[0].Body, "password reset")
	})
	list, _ = st.PendingProposals(effort.Dir(root, info.ID))
	prop2 = list[0]
	if !strings.Contains(prop2.Body, "Build login page") || !strings.Contains(prop2.Body, "password reset") {
		t.Fatalf("proposal 2 body = %q", prop2.Body)
	}

	// ---- Phase 4: User approves the proposal via AcceptProposal (same as `a` key) ----
	if _, err := AcceptProposal(st, root, info.ID, orchID, prop2); err != nil {
		t.Fatal(err)
	}
	waitForE2E(t, func() bool {
		_, phase, err := st.OrchestratorState(orchID)
		return err == nil && phase == store.PhaseBuilding
	})

	// Verify spawn requests are created by advanceBuild().
	waitForE2E(t, func() bool {
		spawns, err := st.PendingSpawns(root)
		return err == nil && len(spawns) > 0
	})

	// ---- Phase 5: Start agents for each spawn, one at a time ----
	for {
		spawns, err := st.PendingSpawns(root)
		if err != nil {
			t.Fatal(err)
		}
		if len(spawns) == 0 {
			// Check if the build is done.
			_, phase, err := st.OrchestratorState(orchID)
			if err == nil && phase == store.PhaseBuilt {
				break
			}
			// No spawns yet — wait and retry.
			time.Sleep(100 * time.Millisecond)
			continue
		}
		sp := spawns[0]
		tf, err := task.Load(sp.TaskPath)
		if err != nil {
			t.Fatal(err)
		}
		if tf.Status != task.StatusPending {
			_ = st.SetSpawnStatus(sp.ID, "started")
			continue
		}
		// Start the agent with a fake model that calls finish.
		agentSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			respondTool(w, "finish", `{"summary":"implemented"}`)
		}))
		tf.Status = task.StatusInProgress
		if err := tf.Write(); err != nil {
			agentSrv.Close()
			t.Fatal(err)
		}
		if err := st.SetSpawnStatus(sp.ID, "started"); err != nil {
			agentSrv.Close()
			t.Fatal(err)
		}
		err = Run(ctx, Options{
			TaskPath:  tf.Path,
			SessionID: "sess-agent",
			DBPath:    dbPath,
			ConfigDir: cfg,
			WorkRoot:  root,
			Client:    model.New(agentSrv.URL, "", "local"),
		})
		agentSrv.Close()
		if err != nil {
			t.Fatal(err)
		}
	}

	// ---- Phase 6: Verify build completed ----
	_, phase, err := st.OrchestratorState(orchID)
	if err != nil {
		t.Fatal(err)
	}
	if phase != store.PhaseBuilt {
		t.Fatalf("final phase = %s", phase)
	}

	// ---- Assertions ----
	planPath := effort.PlanPath(root, info.ID)
	doc, err := plan.LoadPath(planPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Goals) != 2 {
		t.Fatalf("goals = %v", doc.Goals)
	}
	if doc.Goals[0] != "Build login page" || doc.Goals[1] != "Add password reset" {
		t.Fatalf("unexpected goals: %v", doc.Goals)
	}

	// All tasks should be done.
	agents, err := st.ListAgents(root, 50)
	if err != nil || len(agents) == 0 {
		t.Fatalf("agents = %v err = %v", agents, err)
	}
	for _, a := range agents {
		if a.Status != task.StatusDone {
			t.Fatalf("agent %s status = %s", a.ID, a.Status)
		}
	}

	// Verify the orchestrator loop exited cleanly.
	cancel()
	select {
	case err := <-orchDone:
		if err != nil && err != context.Canceled {
			t.Fatalf("orchestrator error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("orchestrator did not stop")
	}
}

func respondTool(w http.ResponseWriter, name, arguments string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{
			"role": "assistant",
			"tool_calls": []any{map[string]any{
				"id": "c1", "type": "function",
				"function": map[string]any{"name": name, "arguments": arguments},
			}},
		}}},
	})
}

func respondText(w http.ResponseWriter, text string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{
			"role": "assistant", "content": text,
		}}},
	})
}

func waitForE2E(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}
