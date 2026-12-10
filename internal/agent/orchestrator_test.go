package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/thejarx/self-control-84/internal/model"
	"github.com/thejarx/self-control-84/internal/paths"
	"github.com/thejarx/self-control-84/internal/plan"
	"github.com/thejarx/self-control-84/internal/project"
	"github.com/thejarx/self-control-84/internal/store"
)

func TestOrchestratorToolsExcludeWrites(t *testing.T) {
	for _, spec := range orchestratorTools {
		fn := spec["function"].(map[string]any)
		switch fn["name"] {
		case "read_file", "list_dir", "search", "propose_plan", "ask_user_question":
		default:
			t.Fatalf("unexpected tool %v", fn["name"])
		}
	}
}

func TestUserMessageRepliesAndSummaryStaysQuiet(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.AddChat(root, "sess", "summary", "TASK-001 Say hello: done"); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		var msg map[string]any
		if n == 1 {
			msg = map[string]any{"role": "assistant", "content": "I would chatter"}
		} else {
			msg = map[string]any{"role": "assistant", "content": "hello back"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunOrchestrator(ctx, OrchestratorOptions{
			Project: root, SessionID: "sess", DBPath: dbPath, ConfigDir: cfg,
			Client: model.New(srv.URL, "", "local"), ID: "orch-abcdef01",
		})
	}()
	waitFor(t, func() bool {
		log, err := st.ChatLog(root, 20)
		_, draft, viewErr := st.ChatView(root, "orch-abcdef01", 20)
		return err == nil && viewErr == nil && len(log) == 0 && draft == "" && calls.Load() >= 1
	})
	if _, err := st.AddChat(root, "sess", "user", "what is next?"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		log, err := st.ChatLog(root, 20)
		if err != nil {
			return false
		}
		for _, line := range log {
			if line.Role == "orchestrator" && line.Body == "hello back" {
				return true
			}
		}
		return false
	})
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("orchestrator did not stop")
	}
	planPath := filepath.Join(root, paths.ProjectMeta, "plan.md")
	body, err := os.ReadFile(planPath)
	if err != nil || !contains(string(body), "## Goals") {
		t.Fatalf("plan changed: %s %v", body, err)
	}
}

func TestUserReplyStreamsIntoDraft(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hold := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello \"}}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		select {
		case <-hold:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"back\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = RunOrchestrator(ctx, OrchestratorOptions{
			Project: root, SessionID: "sess", DBPath: dbPath, ConfigDir: cfg,
			Client: model.New(srv.URL, "", "local"), ID: "orch-abcdef01",
		})
	}()
	if _, err := st.AddChat(root, "sess", "user", "what is next?"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		lines, draft, err := st.ChatView(root, "orch-abcdef01", 20)
		if err != nil || !strings.Contains(draft, "hello") {
			return false
		}
		for _, line := range lines {
			if line.Role == "orchestrator" {
				t.Fatalf("committed while streaming: %+v", lines)
			}
		}
		return true
	})
	close(hold)
	waitFor(t, func() bool {
		lines, draft, err := st.ChatView(root, "orch-abcdef01", 20)
		if err != nil || draft != "" {
			return false
		}
		for _, line := range lines {
			if line.Role == "orchestrator" && line.Body == "hello back" {
				return true
			}
		}
		return false
	})
}

func TestToolStreamLeavesNoChatLine(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hold := make(chan struct{})
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		n := calls.Add(1)
		if n == 1 {
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"peek\"}}]}\n\n")
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"list_dir","arguments":"{\"path\":\".\"}"}}]}}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		select {
		case <-hold:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"all good\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = RunOrchestrator(ctx, OrchestratorOptions{
			Project: root, SessionID: "sess", DBPath: dbPath, ConfigDir: cfg,
			Client: model.New(srv.URL, "", "local"), ID: "orch-abcdef01",
		})
	}()
	if _, err := st.AddChat(root, "sess", "user", "list the project"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		if calls.Load() < 2 {
			return false
		}
		lines, draft, err := st.ChatView(root, "orch-abcdef01", 20)
		if err != nil || draft != "" {
			return false
		}
		for _, line := range lines {
			if line.Role == "orchestrator" {
				return false
			}
		}
		return true
	})
	close(hold)
	waitFor(t, func() bool {
		lines, draft, err := st.ChatView(root, "orch-abcdef01", 20)
		if err != nil || draft != "" {
			return false
		}
		for _, line := range lines {
			if line.Role == "orchestrator" && line.Body == "all good" {
				return true
			}
		}
		return false
	})
}

func TestApprovedProposalIsNotWrittenByOrchestrator(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.AddChat(root, "sess", "user", "add a goal"); err != nil {
		t.Fatal(err)
	}
	next := "# Plan\n\n## Goals\n- Added\n\n## Notes\n"
	raw, _ := json.Marshal(map[string]string{"markdown": next})
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		var msg map[string]any
		if n == 1 {
			msg = map[string]any{
				"role": "assistant",
				"tool_calls": []any{map[string]any{
					"id": "c1", "type": "function",
					"function": map[string]any{"name": "propose_plan", "arguments": string(raw)},
				}},
			}
		} else {
			msg = map[string]any{"role": "assistant", "content": "proposed"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = RunOrchestrator(ctx, OrchestratorOptions{
			Project: root, SessionID: "sess", DBPath: dbPath, ConfigDir: cfg,
			Client: model.New(srv.URL, "", "local"), ID: "orch-abcdef01",
		})
	}()
	var proposal store.Proposal
	waitFor(t, func() bool {
		list, err := st.PendingProposals(root)
		if err != nil || len(list) == 0 {
			return false
		}
		proposal = list[0]
		return true
	})
	if !strings.Contains(proposal.Display, "--- plan.md") || strings.Contains(proposal.Display, "current:") {
		t.Fatalf("display = %s", proposal.Display)
	}
	doc, err := plan.Load(root)
	if err != nil || doc.Body == next {
		t.Fatalf("orchestrator wrote the plan early: %s", doc.Body)
	}
	if err := plan.Write(root, proposal.Body); err != nil {
		t.Fatal(err)
	}
	if err := st.ResolveProposal(proposal.ID, "approved"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		p, err := st.GetProposal(proposal.ID)
		return err == nil && p.Status == "approved"
	})
	doc, err = plan.Load(root)
	if err != nil || !contains(doc.Body, "- Added") {
		t.Fatalf("plan = %s %v", doc.Body, err)
	}
	cancel()
}

func TestActivityMovesThroughTheTurn(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	reply := "# Hello\n\n```\nfmt.Println()\n```\n"
	raw, _ := json.Marshal(map[string]string{"path": "main.go"})
	var calls atomic.Int32
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o, ok, err := st.RunningOrchestrator("sess", root); err == nil && ok {
			mu.Lock()
			seen = append(seen, o.Activity)
			mu.Unlock()
		}
		n := calls.Add(1)
		var msg map[string]any
		if n == 1 {
			msg = map[string]any{
				"role": "assistant",
				"tool_calls": []any{map[string]any{
					"id": "c1", "type": "function",
					"function": map[string]any{"name": "read_file", "arguments": string(raw)},
				}},
			}
		} else {
			msg = map[string]any{"role": "assistant", "content": reply}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
	}))
	defer srv.Close()
	if _, err := st.AddChat(root, "sess", "user", "read the file"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = RunOrchestrator(ctx, OrchestratorOptions{
			Project: root, SessionID: "sess", DBPath: dbPath, ConfigDir: cfg,
			Client: model.New(srv.URL, "", "local"), ID: "orch-abcdef01",
		})
	}()
	waitFor(t, func() bool {
		log, err := st.ChatLog(root, 10)
		if err != nil {
			return false
		}
		for _, line := range log {
			if line.Role == "orchestrator" && line.Body == strings.TrimSpace(reply) {
				return true
			}
		}
		return false
	})
	o, ok, err := st.RunningOrchestrator("sess", root)
	if err != nil || !ok || o.Activity != "" {
		t.Fatalf("activity %q ok %v err %v seen %v", o.Activity, ok, err, seen)
	}
	mu.Lock()
	got := append([]string(nil), seen...)
	mu.Unlock()
	if len(got) < 2 || got[0] != "thinking" || got[1] != "tool:read_file" {
		t.Fatalf("seen %v", got)
	}
	cancel()
}

func TestMentionInstructionOmitsFileBody(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	const sentinel = "SENTINEL_7f3a_FILE_BODY"
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"+sentinel+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var mu sync.Mutex
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		body = string(b)
		mu.Unlock()
		msg := map[string]any{"role": "assistant", "content": "noted"}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
	}))
	defer srv.Close()
	if _, err := st.AddChat(root, "sess", "user", "see @main.go and @missing.go"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = RunOrchestrator(ctx, OrchestratorOptions{
			Project: root, SessionID: "sess", DBPath: dbPath, ConfigDir: cfg,
			Client: model.New(srv.URL, "", "local"), ID: "orch-abcdef01",
		})
	}()
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return strings.Contains(body, "main.go")
	})
	mu.Lock()
	got := body
	mu.Unlock()
	body = got
	if !strings.Contains(body, "Read each of these paths with read_file before answering:") {
		t.Fatalf("body %s", body)
	}
	if strings.Contains(body, sentinel) {
		t.Fatal("file body was pasted into the prompt")
	}
	if strings.Contains(body, "missing.go") && strings.Contains(body, "Read each of these paths") {
		idx := strings.Index(body, "Read each of these paths")
		if strings.Contains(body[idx:], "missing.go") {
			t.Fatalf("missing path was added to the instruction: %s", body[idx:])
		}
	}
	cancel()
}

func TestFitChatKeepsShortReply(t *testing.T) {
	in := "# Hello\n\n```\nfmt.Println()\n```"
	if got := fitChat(in); got != in {
		t.Fatalf("got %q", got)
	}
	plain := "hello\n\nworld"
	if got := fitChat("  " + plain + "  "); got != plain {
		t.Fatalf("plain %q", got)
	}
}

func TestFitChatOmitsFileHandoff(t *testing.T) {
	page := "<!DOCTYPE html>\n<html>\n<body>\n<h1>Hello</h1>\n</body>\n</html>\n"
	got := fitChat("Create hello_world.html with these contents:\n\n```html\n" + page + "```")
	if got != chatCodeOmitted || strings.Contains(got, "DOCTYPE") {
		t.Fatalf("got %q", got)
	}
	exact := "```\n" + fencedLines(chatMaxFenceLines, func(i int) string { return fmt.Sprintf("keep %d", i) }) + "```"
	if got := fitChat(exact); got != exact {
		t.Fatalf("short fence changed: %q", got)
	}
}

func TestFitChatKeepsExplanationAroundAFence(t *testing.T) {
	body := fencedLines(8, func(i int) string { return fmt.Sprintf("line %d", i) })
	in := "The login form lives in three places.\nThe handler checks the token.\nThe template is server-rendered.\n\n```go\n" + body + "```"
	got := fitChat(in)
	if strings.Contains(got, "line 0") {
		t.Fatalf("fence kept: %s", got)
	}
	if !strings.Contains(got, "The handler checks the token.") || !strings.Contains(got, "(omitted 8 lines)") {
		t.Fatalf("got %s", got)
	}
}

func TestFitChatReplacesCodeOnlyDump(t *testing.T) {
	dump := "```\n" + fencedLines(30, func(int) string { return "fmt.Println()" }) + "```"
	if got := fitChat(dump); got != chatCodeOmitted {
		t.Fatalf("got %q", got)
	}
	tilde := "~~~\n" + fencedLines(20, func(int) string { return "x" }) + "~~~"
	if got := fitChat(tilde); got != chatCodeOmitted {
		t.Fatalf("tilde %q", got)
	}
}

func TestFitChatTruncatesLongProse(t *testing.T) {
	in := strings.Repeat("á", chatMaxRunes+10)
	got := fitChat(in)
	if !strings.HasSuffix(got, "\n\n(truncated)") {
		t.Fatalf("got %q", got)
	}
	body := strings.TrimSuffix(got, "\n\n(truncated)")
	if utf8.RuneCountInString(body) != chatMaxRunes {
		t.Fatalf("runes %d", utf8.RuneCountInString(body))
	}
}

func TestLongFenceIsOmittedFromChat(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	dump := "```go\n" + fencedLines(30, func(i int) string { return fmt.Sprintf("fmt.Println(%d)", i) }) + "```"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		msg := map[string]any{"role": "assistant", "content": dump}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
	}))
	defer srv.Close()
	if _, err := st.AddChat(root, "sess", "user", "change main.go"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = RunOrchestrator(ctx, OrchestratorOptions{
			Project: root, SessionID: "sess", DBPath: dbPath, ConfigDir: cfg,
			Client: model.New(srv.URL, "", "local"), ID: "orch-abcdef01",
		})
	}()
	waitFor(t, func() bool {
		log, err := st.ChatLog(root, 10)
		if err != nil {
			return false
		}
		for _, line := range log {
			if line.Role == "orchestrator" {
				if line.Body != chatCodeOmitted || strings.Contains(line.Body, "fmt.Println(0)") {
					t.Fatalf("stored %q", line.Body)
				}
				return true
			}
		}
		return false
	})
}

func TestReadResultReachesTheModel(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	file := "```go\n" + fencedLines(20, func(i int) string { return fmt.Sprintf("sentinel-line-%d", i) }) + "```\n"
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	raw, _ := json.Marshal(map[string]string{"path": "main.go"})
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		n := len(bodies)
		mu.Unlock()
		var msg map[string]any
		if n == 1 {
			msg = map[string]any{
				"role": "assistant",
				"tool_calls": []any{map[string]any{
					"id": "c1", "type": "function",
					"function": map[string]any{"name": "read_file", "arguments": string(raw)},
				}},
			}
		} else {
			msg = map[string]any{"role": "assistant", "content": "seen"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
	}))
	defer srv.Close()
	if _, err := st.AddChat(root, "sess", "user", "read the file"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = RunOrchestrator(ctx, OrchestratorOptions{
			Project: root, SessionID: "sess", DBPath: dbPath, ConfigDir: cfg,
			Client: model.New(srv.URL, "", "local"), ID: "orch-abcdef01",
		})
	}()
	waitFor(t, func() bool {
		log, err := st.ChatLog(root, 10)
		if err != nil {
			return false
		}
		for _, line := range log {
			if line.Role == "orchestrator" && line.Body == "seen" {
				return true
			}
		}
		return false
	})
	mu.Lock()
	got := append([]string(nil), bodies...)
	mu.Unlock()
	if len(got) < 2 || !strings.Contains(got[1], "sentinel-line-19") || strings.Contains(got[1], "(omitted") {
		t.Fatalf("tool result was not transmitted: %s", got)
	}
}

func TestProposePlanKeepsLongMarkdown(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.AddChat(root, "sess", "user", "add a goal"); err != nil {
		t.Fatal(err)
	}
	next := "# Plan\n\n## Goals\n- Ship login\n\n## Notes\n\n```go\n" +
		fencedLines(20, func(i int) string { return fmt.Sprintf("plan-line-%d", i) }) + "```\n"
	raw, _ := json.Marshal(map[string]string{"markdown": next})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		msg := map[string]any{
			"role": "assistant",
			"tool_calls": []any{map[string]any{
				"id": "c1", "type": "function",
				"function": map[string]any{"name": "propose_plan", "arguments": string(raw)},
			}},
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = RunOrchestrator(ctx, OrchestratorOptions{
			Project: root, SessionID: "sess", DBPath: dbPath, ConfigDir: cfg,
			Client: model.New(srv.URL, "", "local"), ID: "orch-abcdef01",
		})
	}()
	var proposal store.Proposal
	waitFor(t, func() bool {
		list, err := st.PendingProposals(root)
		if err != nil || len(list) == 0 {
			return false
		}
		proposal = list[0]
		return true
	})
	if proposal.Body != strings.TrimSpace(next) || !strings.Contains(proposal.Body, "plan-line-19") {
		t.Fatalf("plan body = %s", proposal.Body)
	}
}

func fencedLines(n int, line func(int) string) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString(line(i))
		b.WriteByte('\n')
	}
	return b.String()
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || (len(sub) > 0 && indexOf(s, sub) >= 0))
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
