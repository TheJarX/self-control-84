package tui

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/thejarx/self-control-84/internal/effort"
	"github.com/thejarx/self-control-84/internal/plan"
	"github.com/thejarx/self-control-84/internal/project"
	"github.com/thejarx/self-control-84/internal/store"
	"github.com/thejarx/self-control-84/internal/task"
)

func TestApproveAndDestructiveConfirm(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, cfg)
	if err := db.InsertAgent(store.Agent{
		ID: "agent-abcdef01", SessionID: "sess", ProjectPath: root,
		TaskID: "TASK-009", TaskPath: filepath.Join(root, ".ctrl84", "tasks", "missing.md"),
		PID: 1, Status: "blocked",
	}); err != nil {
		t.Fatal(err)
	}
	id, err := db.InsertRequest(store.Request{
		AgentID: "agent-abcdef01", ProjectPath: root, Kind: "command",
		Display: "echo hi", Payload: `["echo","hi"]`, RuleKey: "argv:test",
	})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{ConfigDir: cfg, SessionID: "sess", DB: db, CWD: root})
	m.screen = scrAttn
	m.pending = []store.Request{{ID: id, AgentID: "agent-abcdef01", Display: "echo hi"}}
	m.resolve("approved_once")
	got, err := db.GetRequest(id)
	if err != nil || got.Status != "approved_once" {
		t.Fatalf("%v %+v", err, got)
	}

	destr, err := db.InsertRequest(store.Request{
		AgentID: "agent-abcdef01", ProjectPath: root, Kind: "command",
		Display: "git push --force", Payload: `[]`, Destructive: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	m.pending = []store.Request{{ID: destr, Destructive: true, Display: "git push --force"}}
	m.attnIdx = 0
	m.resolve("approved_session")
	if m.note == "" || m.armed {
		t.Fatalf("session on destructive: armed %v note %q", m.armed, m.note)
	}
	still, _ := db.GetRequest(destr)
	if still.Status != "pending" {
		t.Fatalf("status %s", still.Status)
	}
	m.resolve("approved_once")
	if !m.armed {
		t.Fatal("expected arm")
	}
	m.confirm()
	still, _ = db.GetRequest(destr)
	if still.Status != "approved_once" {
		t.Fatalf("status %s", still.Status)
	}
}

func TestDashboardPinsSelectionAndPlanSplitsAgents(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.projects = []string{"/work/demo", "/work/other"}
	body := m.View().Content
	for _, want := range []string{"Agents", "Attention", "Working", "Done", "New project", "demo"} {
		if !strings.Contains(body, want) {
			t.Fatalf("dashboard missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "Fix auth") {
		t.Fatalf("agent title leaked onto the home screen:\n%s", body)
	}
	m.mouseClick(0, m.hits.projectRow0+1, tea.MouseLeft)
	if m.dashSel != 1 || m.selectedProject() != "/work/demo" {
		t.Fatalf("sel %d project %s hits %+v", m.dashSel, m.selectedProject(), m.hits)
	}
	m.openRoot = "/work/demo"
	m.goals = []string{"Ship the dashboard"}
	m.agents = []agentRow{
		{Agent: store.Agent{ID: "agent-aaaaaaa1", ProjectPath: "/work/demo", TaskID: "TASK-001", Status: task.StatusInProgress}, Title: "Fix auth"},
		{Agent: store.Agent{ID: "agent-bbbbbbb2", ProjectPath: "/work/demo", TaskID: "TASK-002", Status: task.StatusDone}, Title: "Old work"},
	}
	m.rebuildRows()
	m.screen = scrPlan
	body = m.View().Content
	if !strings.Contains(body, "Ship the dashboard") || !strings.Contains(body, "Fix auth") || !strings.Contains(body, "Old work") {
		t.Fatalf("plan:\n%s", body)
	}
	m.screen = scrDash
	if strings.Contains(m.View().Content, "Old work") {
		t.Fatal("finished agent is on the main list")
	}
}

func TestInitPromptAndPlanConfirm(t *testing.T) {
	cfg := t.TempDir()
	parent := t.TempDir()
	if _, err := project.EnsureConfigDir(cfg); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, cfg)
	target := filepath.Join(parent, "app")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	m := New(Config{ConfigDir: cfg, SessionID: "sess", DB: db, CWD: parent})
	m.screen = scrInit
	m.input.SetValue("missing")
	if cmd := m.submitInit(); cmd != nil {
		t.Fatal("missing directory should not reload")
	}
	if m.note == "" {
		t.Fatal("expected an error")
	}
	m.input.SetValue("app")
	if cmd := m.submitInit(); cmd == nil {
		t.Fatal("expected reload")
	}
	got, err := project.VisibleProjects(cfg, parent)
	if err != nil || len(got) != 1 || got[0] != target {
		t.Fatalf("%v %#v", err, got)
	}
	planPath := filepath.Join(target, ".ctrl84", "plan.md")
	before, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	id, err := db.InsertProposal(store.Proposal{
		OrchestratorID: "orch-abcdef01", ProjectPath: target,
		Body: "# Plan\n\n## Goals\n- Added\n", Display: "proposed", Status: "pending",
	})
	if err != nil {
		t.Fatal(err)
	}
	m.openRoot = target
	m.rows = []planRow{{kind: "plan", proposal: store.Proposal{ID: id, Body: "# Plan\n\n## Goals\n- Kept\n"}}}
	m.rowIdx = 0
	m.screen = scrPlan
	m.onKey(tea.KeyPressMsg{Text: "d"})
	same, err := os.ReadFile(planPath)
	if err != nil || string(same) != string(before) {
		t.Fatal("deny wrote the plan")
	}
	if _, err := db.InsertProposal(store.Proposal{
		OrchestratorID: "orch-abcdef01", ProjectPath: target,
		Body: "# Plan\n\n## Goals\n- Added\n", Display: "proposed",
	}); err != nil {
		t.Fatal(err)
	}
	list, err := db.PendingProposals(target)
	if err != nil || len(list) != 1 {
		t.Fatalf("%v %+v", err, list)
	}
	m.rows = []planRow{{kind: "plan", proposal: list[0]}}
	m.onKey(tea.KeyPressMsg{Text: "a"})
	doc, err := plan.Load(target)
	if err != nil || len(doc.Goals) != 1 || doc.Goals[0] != "Added" {
		t.Fatalf("%v %+v", err, doc)
	}
}

func TestPlanProposalDoesNotHijackApprovalKeys(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, cfg)
	if err := db.InsertAgent(store.Agent{
		ID: "agent-abcdef01", SessionID: "sess", ProjectPath: root,
		TaskID: "TASK-001", TaskPath: filepath.Join(root, "missing.md"), Status: "blocked",
	}); err != nil {
		t.Fatal(err)
	}
	req, err := db.InsertRequest(store.Request{
		AgentID: "agent-abcdef01", ProjectPath: root, Kind: "command",
		Display: "echo hi", Payload: `["echo","hi"]`, RuleKey: "argv:test",
	})
	if err != nil {
		t.Fatal(err)
	}
	planBody := "# Plan\n\n## Goals\n- Ship\n"
	prop, err := db.InsertProposal(store.Proposal{
		OrchestratorID: "orch-abcdef01", ProjectPath: root, Body: planBody, Display: "plan", Status: "pending",
	})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{ConfigDir: cfg, SessionID: "sess", DB: db, CWD: root})
	m.openRoot = root
	m.screen = scrPlan
	m.focus = focusWork
	m.pending = []store.Request{{ID: req, ProjectPath: root, Display: "echo hi"}}
	m.proposals = []store.Proposal{{ID: prop, ProjectPath: root, Body: planBody, Status: "pending"}}
	m.rebuildRows()
	found := false
	for i, row := range m.rows {
		if row.kind == "attention" {
			m.rowIdx = i
			found = true
			break
		}
	}
	if !found {
		t.Fatal("no attention row")
	}
	m.onKey(tea.KeyPressMsg{Text: "a"})
	got, err := db.GetRequest(req)
	if err != nil || got.Status != "approved_once" {
		t.Fatalf("request %v %+v", err, got)
	}
	p, err := db.GetProposal(prop)
	if err != nil || p.Status != "pending" {
		t.Fatalf("proposal changed: %v %+v", err, p)
	}
}

func TestBatchApproveSkipsDestructiveAndProjectGrantSurvivesQuit(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, cfg)
	if err := db.InsertAgent(store.Agent{
		ID: "agent-abcdef01", SessionID: "sess", ProjectPath: root,
		TaskID: "TASK-001", TaskPath: filepath.Join(root, "missing.md"), PID: 1, Status: "blocked",
	}); err != nil {
		t.Fatal(err)
	}
	mk := func(key string, destructive bool) int64 {
		t.Helper()
		id, err := db.InsertRequest(store.Request{
			AgentID: "agent-abcdef01", ProjectPath: root, Kind: "command",
			Display: key, Payload: "[]", RuleKey: key, Destructive: destructive,
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	sameA := mk("cap:git.status", false)
	sameB := mk("cap:git.status", false)
	destr := mk("git_push_force", true)
	m := New(Config{ConfigDir: cfg, SessionID: "sess", DB: db, CWD: root})
	m.screen = scrAttn
	m.pending = []store.Request{
		{ID: sameA, ProjectPath: root, RuleKey: "cap:git.status"},
		{ID: sameB, ProjectPath: root, RuleKey: "cap:git.status"},
		{ID: destr, ProjectPath: root, RuleKey: "git_push_force", Destructive: true},
	}
	m.batch(false)
	for _, id := range []int64{sameA, sameB} {
		got, err := db.GetRequest(id)
		if err != nil || got.Status != "approved_once" {
			t.Fatalf("id %d %v %+v", id, err, got)
		}
	}
	got, err := db.GetRequest(destr)
	if err != nil || got.Status != "pending" {
		t.Fatalf("destructive %v %+v", err, got)
	}
	if !strings.Contains(m.note, "skipped 1") {
		t.Fatalf("note %q", m.note)
	}

	keep := mk("argv:echo", false)
	m.pending = []store.Request{{ID: keep, ProjectPath: root, RuleKey: "argv:echo"}}
	m.attnIdx = 0
	m.rememberProject()
	grants, err := db.ProjectGrants(root)
	if err != nil || len(grants) != 1 || grants[0] != "argv:echo" {
		t.Fatalf("%v %v", err, grants)
	}
	if err := db.DeleteSession("sess"); err != nil {
		t.Fatal(err)
	}
	grants, err = db.ProjectGrants(root)
	if err != nil || len(grants) != 1 {
		t.Fatalf("project grant deleted: %v %v", err, grants)
	}
}

func TestShutdownFailsSessionAgents(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	tf, err := task.Create(root, "work", []string{"LocalDev"}, "agent-abcdef01", "", "")
	if err != nil {
		t.Fatal(err)
	}
	tf.Status = task.StatusInProgress
	if err := tf.Write(); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, cfg)
	if err := db.InsertAgent(store.Agent{
		ID: "agent-abcdef01", SessionID: "sess", ProjectPath: root,
		TaskID: tf.ID, TaskPath: tf.Path, PID: 1, Status: task.StatusInProgress,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddGrant("sess", root, "argv:x"); err != nil {
		t.Fatal(err)
	}
	m := New(Config{ConfigDir: cfg, SessionID: "sess", DB: db})
	stopAgents(db, m.session, nil)
	got, err := task.Load(tf.Path)
	if err != nil || got.Status != task.StatusFailed {
		t.Fatalf("%v %+v", err, got)
	}
	grants, err := db.Grants("sess", root)
	if err != nil || len(grants) != 0 {
		t.Fatalf("grants %v %v", err, grants)
	}
}

func TestChatSendShowsBeforeAReply(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, cfg)
	m := New(Config{
		ConfigDir: cfg, SessionID: "sess", DB: db, CWD: root,
		Global: project.GlobalConfig{Model: project.ModelConfig{BaseURL: "http://example.invalid", Name: "local"}},
	})
	m.openRoot = root
	m.screen = scrPlan
	m.focus = focusChat
	m.input.SetValue("hello orchestrator")
	if cmd := m.submitChat(); cmd == nil {
		t.Fatal("expected a refresh")
	}
	if len(m.chats) != 1 || m.chats[0].Body != "hello orchestrator" || m.chatStatus != "sending" {
		t.Fatalf("local %+v status %q", m.chats, m.chatStatus)
	}
	log, err := db.ChatLog(root, 10)
	if err != nil || len(log) != 1 || log[0].Body != "hello orchestrator" {
		t.Fatalf("%v %+v", err, log)
	}
}

func TestTranscriptShowsDraftOnce(t *testing.T) {
	m := New(Config{})
	m.chats = []store.Chat{{Role: "user", Body: "hi"}}
	m.draft = "hello"
	got := m.transcript(40)
	if !strings.Contains(got, "hello") || !strings.Contains(got, "▌") {
		t.Fatalf("draft %q", got)
	}
	m.chats = append(m.chats, store.Chat{Role: "orchestrator", Body: "hello"})
	got = m.transcript(40)
	if strings.Count(got, "hello") != 1 || strings.Contains(got, "▌") {
		t.Fatalf("duplicated %q", got)
	}
	m.draft = "hello"
	m.orchRunning = true
	m.orchActivity = "thinking"
	if m.pollInterval() != 50*time.Millisecond || m.statusText() != "idle" {
		t.Fatalf("interval %s status %q", m.pollInterval(), m.statusText())
	}
}

func TestMarkdownKeepsSource(t *testing.T) {
	src := "# Title\n\n```\nfmt.Println()\n```\n"
	out := RenderMarkdown(src, 40)
	if !strings.Contains(out, "Title") || !strings.Contains(out, "fmt.Println") {
		t.Fatalf("rendered %q", out)
	}
	if out == src {
		t.Fatal("markdown was not rendered")
	}
	styled := RenderMarkdown("See **bold** and `code` and *em*.\n- item **here**\n", 40)
	for _, want := range []string{"bold", "code", "em", "here"} {
		if !strings.Contains(styled, want) {
			t.Fatalf("missing %q in %q", want, styled)
		}
	}
	fenced := RenderMarkdown("```\n**stay**\n```\n", 40)
	if !strings.Contains(fenced, "**stay**") {
		t.Fatalf("fence parsed inline %q", fenced)
	}
}

func TestMentionFilterSkipsGit(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "config"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".ctrl84", "worktrees", "TASK-001"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".ctrl84", "worktrees", "TASK-001", "main.go"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := projectFiles(root, "main")
	if len(got) != 1 || got[0] != "main.go" {
		t.Fatalf("files %v", got)
	}
}

func TestMaximizeReturnsToSplit(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.screen = scrPlan
	m.focus = focusChat
	m.openRoot = "/work/demo"
	m.onKey(tea.KeyPressMsg{Text: "z"})
	if !m.chatMax || m.screen != scrPlan {
		t.Fatalf("max %v screen %v", m.chatMax, m.screen)
	}
	m.onKey(tea.KeyPressMsg{Text: "q"})
	if m.chatMax || m.screen != scrPlan {
		t.Fatalf("after q max %v screen %v", m.chatMax, m.screen)
	}
}

func TestBuildKeysDoNotConfirmDestructive(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, cfg)
	if err := db.InsertOrchestrator(store.Orchestrator{
		ID: "orch-abcdef01", SessionID: "sess", ProjectPath: root, Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetPhase("orch-abcdef01", store.PhaseAwaitingBuild); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertAgent(store.Agent{
		ID: "agent-abcdef01", SessionID: "sess", ProjectPath: root,
		TaskID: "TASK-001", TaskPath: filepath.Join(root, "missing.md"), Status: "blocked",
	}); err != nil {
		t.Fatal(err)
	}
	req, err := db.InsertRequest(store.Request{
		AgentID: "agent-abcdef01", ProjectPath: root, Kind: "command",
		Display: "git push --force", Destructive: true, Status: "pending",
	})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{ConfigDir: cfg, SessionID: "sess", DB: db, CWD: root})
	m.openRoot = root
	m.screen = scrAttn
	m.orchLiveID = "orch-abcdef01"
	m.orchPhase = store.PhaseAwaitingBuild
	m.pending = []store.Request{{ID: req, Destructive: true, Display: "git push --force"}}
	m.resolve("approved_once")
	if !m.armed {
		t.Fatal("expected destructive confirm")
	}
	m.onKey(tea.KeyPressMsg{Text: "y"})
	got, err := db.GetRequest(req)
	if err != nil || got.Status != "approved_once" {
		t.Fatalf("request %v %+v", err, got)
	}
	_, phase, err := db.OrchestratorState("orch-abcdef01")
	if err != nil || phase != store.PhaseAwaitingBuild {
		t.Fatalf("phase changed to %s %v", phase, err)
	}
}

func TestShiftJKMovesSections(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.screen = scrPlan
	m.focus = focusWork
	m.openRoot = "/work/demo"
	m.goals = []string{"Ship"}
	m.agents = []agentRow{
		{Agent: store.Agent{ID: "agent-aaaaaaa1", ProjectPath: "/work/demo", TaskID: "TASK-001", Status: task.StatusInProgress}, Title: "Fix auth"},
		{Agent: store.Agent{ID: "agent-bbbbbbb2", ProjectPath: "/work/demo", TaskID: "TASK-002", Status: task.StatusInProgress}, Title: "Second"},
		{Agent: store.Agent{ID: "agent-cccccccc", ProjectPath: "/work/demo", TaskID: "TASK-003", Status: task.StatusDone}, Title: "Old"},
	}
	m.rebuildRows()
	if m.statusSection != "goals" || m.rowIdx != -1 {
		t.Fatalf("start %s %d", m.statusSection, m.rowIdx)
	}
	m.onKey(tea.KeyPressMsg{Text: "j"})
	if m.statusSection != "goals" {
		t.Fatal("j left Goals")
	}
	m.onKey(tea.KeyPressMsg{Text: "J"})
	if m.statusSection != "active" || m.rows[m.rowIdx].label == "" || !strings.Contains(m.rows[m.rowIdx].agent.Title, "Fix auth") {
		t.Fatalf("active %+v", m.rows[m.rowIdx])
	}
	m.onKey(tea.KeyPressMsg{Text: "j"})
	if m.rows[m.rowIdx].agent.Title != "Second" {
		t.Fatalf("row %s", m.rows[m.rowIdx].agent.Title)
	}
	m.onKey(tea.KeyPressMsg{Text: "j"})
	if m.rows[m.rowIdx].agent.Title != "Second" {
		t.Fatal("j crossed out of Active")
	}
	m.onKey(tea.KeyPressMsg{Text: "J"})
	if m.statusSection != "done" || m.rows[m.rowIdx].agent.Title != "Old" {
		t.Fatalf("done %s %s", m.statusSection, m.rows[m.rowIdx].agent.Title)
	}
	m.onKey(tea.KeyPressMsg{Text: "J"})
	if m.statusSection != "attention" || m.rowIdx != -1 {
		t.Fatalf("attention %s %d", m.statusSection, m.rowIdx)
	}
	m.onKey(tea.KeyPressMsg{Text: "J"})
	if m.statusSection != "plan" || m.workMax {
		t.Fatalf("plan %s max %v", m.statusSection, m.workMax)
	}
	m.onKey(tea.KeyPressMsg{Text: "J"})
	if !m.workMax {
		t.Fatal("J on Plan should open it")
	}
	m.onKey(tea.KeyPressMsg{Text: "K"})
	if m.workMax || m.statusSection != "attention" {
		t.Fatalf("back %s max %v", m.statusSection, m.workMax)
	}
	m.focus = focusChat
	m.chatInsert = true
	m.input.Focus()
	m.input.SetValue("")
	m.onKey(tea.KeyPressMsg{Text: "J"})
	if m.input.Value() != "J" || m.statusSection != "attention" {
		t.Fatalf("insert J %q section %s", m.input.Value(), m.statusSection)
	}
}

func TestInsertModeTypesZ(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.screen = scrPlan
	m.focus = focusChat
	m.chatInsert = true
	m.input.Focus()
	m.onKey(tea.KeyPressMsg{Text: "z"})
	if m.chatMax || m.input.Value() != "z" {
		t.Fatalf("insert z: max %v value %q", m.chatMax, m.input.Value())
	}
	m.onKey(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.chatInsert {
		t.Fatal("esc should leave insert mode")
	}
	m.onKey(tea.KeyPressMsg{Text: "z"})
	if !m.chatMax {
		t.Fatal("view mode z should maximize")
	}
	before := m.input.Value()
	m.onKey(tea.KeyPressMsg{Text: "j"})
	if m.input.Value() != before {
		t.Fatalf("view mode j typed %q", m.input.Value())
	}
}

func TestProposalPaneAndApproveStartsBuild(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, cfg)
	if err := db.InsertOrchestrator(store.Orchestrator{
		ID: "orch-abcdef01", SessionID: "sess", ProjectPath: root, Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	body := "# Proposed\n\n## Goals\n- Ship\n"
	id, err := db.InsertProposal(store.Proposal{
		OrchestratorID: "orch-abcdef01", ProjectPath: root, Body: body, Display: "plan", Status: "pending",
	})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{ConfigDir: cfg, SessionID: "sess", DB: db, CWD: root})
	m.openRoot = root
	m.screen = scrPlan
	m.width = 100
	m.height = 24
	m.orchLiveID = "orch-abcdef01"
	m.proposals = []store.Proposal{{ID: id, ProjectPath: root, Body: body, Status: "pending"}}
	m.goals = []string{"Ship"}
	m.rebuildRows()
	first := m.View().Content
	for _, want := range []string{"Goals", "Active", "Proposed"} {
		if !strings.Contains(first, want) {
			t.Fatalf("status missing %q:\n%s", want, first)
		}
	}
	m.focus = focusWork
	for i, row := range m.rows {
		if row.kind == "plan" {
			m.rowIdx = i
		}
	}
	m.onKey(tea.KeyPressMsg{Text: "z"})
	if !m.workMax {
		t.Fatal("plan section did not open")
	}
	opened := m.View().Content
	if strings.Contains(opened, "Active") || !strings.Contains(opened, "Proposed") || !strings.Contains(opened, "Chat") {
		t.Fatalf("inspect view:\n%s", opened)
	}
	m.onKey(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.workMax || !strings.Contains(m.View().Content, "Active") {
		t.Fatal("esc did not return to the status list")
	}
	m.focus = focusChat
	m.onKey(tea.KeyPressMsg{Text: "z"})
	if !m.chatMax || m.workMax {
		t.Fatalf("chat max %v work max %v", m.chatMax, m.workMax)
	}
	m.chatMax = false
	m.focus = focusWork
	m.onKey(tea.KeyPressMsg{Text: "a"})
	doc, err := plan.Load(root)
	if err != nil || !strings.Contains(doc.Body, "Proposed") {
		t.Fatalf("plan %s %v", doc.Body, err)
	}
	_, phase, err := db.OrchestratorState("orch-abcdef01")
	if err != nil || phase != store.PhaseBuilding {
		t.Fatalf("phase %s %v", phase, err)
	}
}

func TestEffortListKeepsItsCursor(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.screen = scrRepo
	m.openRoot = "/work/demo"
	m.statusSection = "goals"
	m.rowIdx = -1
	m.efforts = []effort.Info{{ID: "demo", Name: "demo"}}
	m.rebuildRows()
	if m.rowIdx != 0 {
		t.Fatalf("cursor %d", m.rowIdx)
	}
	m.onKey(tea.KeyPressMsg{Text: "j"})
	m.rebuildRows()
	if m.rowIdx != 0 {
		t.Fatalf("poll cleared the only effort: %d", m.rowIdx)
	}
	if m.rowIdx < 0 || m.rowIdx >= len(m.efforts) {
		t.Fatal("enter would not open the effort")
	}
}

func TestEffortNameStaysOnTheList(t *testing.T) {
	root := filepath.Join(t.TempDir(), "billing")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := t.TempDir()
	db := openDB(t, cfg)
	m := New(Config{ConfigDir: cfg, SessionID: "sess", DB: db, CWD: root})
	m.screen = scrRepo
	m.openRoot = root
	m.width = 80
	m.height = 24
	m.onKey(tea.KeyPressMsg{Text: "n"})
	if m.screen != scrRepo || !m.namingEffort || m.input.Value() != "billing" {
		t.Fatalf("screen %v naming %v value %q", m.screen, m.namingEffort, m.input.Value())
	}
	body := m.View().Content
	if !strings.Contains(body, "Efforts") || !strings.Contains(body, "billing") {
		t.Fatalf("prompt left the list:\n%s", body)
	}
	m.onKey(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.namingEffort || m.screen != scrRepo {
		t.Fatal("esc left the repository screen")
	}
	m.onKey(tea.KeyPressMsg{Text: "n"})
	m.onKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != scrPlan || m.effort != "billing" {
		t.Fatalf("created screen %v effort %s note %q", m.screen, m.effort, m.note)
	}
	if _, err := os.Stat(filepath.Join(root, ".ctrl84", "efforts", "billing", "plan.md")); err != nil {
		t.Fatal(err)
	}
}

func TestGoalsChecklistAndProgress(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.screen = scrPlan
	m.openRoot = "/work/demo"
	m.width = 100
	m.height = 24
	m.goals = []string{"Ship login", "Ship billing"}
	m.goalMarks = []string{"done", ""}
	body := m.renderWork(40, 20)
	if !strings.Contains(body, "[x] Ship login") || !strings.Contains(body, "[ ] Ship billing") {
		t.Fatalf("checks:\n%s", body)
	}
	if strings.Contains(body, "The plan is built.") {
		t.Fatal("built line while a goal is open")
	}
	footer := m.planFooter()
	if !strings.Contains(footer, "1/2") || !strings.Contains(footer, "50%") {
		t.Fatalf("footer %q", footer)
	}
	m.goals = nil
	m.goalMarks = nil
	if !strings.Contains(m.planFooter(), "0/0") || !strings.Contains(m.planFooter(), "0%") {
		t.Fatalf("empty footer %q", m.planFooter())
	}
	m.goals = []string{"Ship login"}
	m.goalMarks = []string{"done"}
	body = m.renderWork(40, 20)
	if !strings.Contains(body, "[x] Ship login") || !strings.Contains(body, "The plan is built.") {
		t.Fatalf("built:\n%s", body)
	}
	wide := m.renderPlan()
	if !strings.Contains(wide, "│") {
		t.Fatal("missing vertical rule")
	}
	m.width = 40
	narrow := m.renderPlan()
	if !strings.Contains(narrow, "─") {
		t.Fatal("missing horizontal rule")
	}
}

func TestPlanAndChatStayCachedWhileThinking(t *testing.T) {
	m := New(Config{})
	m.orchRunning = true
	m.orchActivity = "thinking"
	m.planBody = "# Goals\n\n- one\n"
	if cmd := m.spinCmd(); cmd == nil || !m.spinning {
		t.Fatal("spinner did not start")
	}
	if cmd := m.spinCmd(); cmd != nil {
		t.Fatal("second poll started another spinner")
	}
	_ = m.renderPlanDoc(40, 12)
	_ = m.renderPlanDoc(40, 12)
	if m.planPaints != 1 {
		t.Fatalf("plan paints %d", m.planPaints)
	}
	m.chats = []store.Chat{{ID: 1, Role: "user", Body: "confirm the plan"}}
	_ = m.transcript(40)
	painted := m.chatPaints
	m.draft = "looking"
	_ = m.transcript(40)
	if m.chatPaints != painted+1 {
		t.Fatalf("draft paint %d from %d", m.chatPaints, painted)
	}
	_ = m.transcript(40)
	if m.chatPaints != painted+1 {
		t.Fatalf("draft repainted %d", m.chatPaints)
	}
}

func TestSpinnerOnlyWhenBusy(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.orchRunning = true
	m.orchActivity = "thinking"
	first := m.statusLine()
	m.spinFrame = 1
	second := m.statusLine()
	if first == second || !strings.Contains(first, "thinking") {
		t.Fatalf("spinner %q %q", first, second)
	}
	m.orchActivity = ""
	m.chatStatus = ""
	idle := m.statusLine()
	if strings.Contains(idle, spinGlyph(0)) || idle != "idle" {
		t.Fatalf("idle %q", idle)
	}
}

func TestDashboardStartsPendingSpawn(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, cfg)
	tf, err := task.Create(root, "Ship one", []string{"LocalDev"}, "agent-spawn01", "", "")
	if err != nil {
		t.Fatal(err)
	}
	id, err := db.InsertSpawn(root, tf.Path)
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{ConfigDir: cfg, SessionID: "sess", DB: db, CWD: root})
	m.pendingSpawns = []store.Spawn{{ID: id, ProjectPath: root, TaskPath: tf.Path, Status: "pending"}}
	m.kickSpawns()
	t.Cleanup(func() {
		if p := m.procs[tf.Agent]; p != nil {
			_ = p.Kill()
		}
	})
	if m.procs[tf.Agent] == nil {
		t.Fatal("spawn was not started")
	}
	pending, err := db.PendingSpawns(root)
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending %+v %v", pending, err)
	}
	got, err := task.Load(tf.Path)
	if err != nil || got.Status != task.StatusInProgress {
		t.Fatalf("status %s %v", got.Status, err)
	}
}

func TestChatViewInsertAndProposalKeys(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, cfg)
	if err := db.InsertOrchestrator(store.Orchestrator{
		ID: "orch-abcdef01", SessionID: "sess", ProjectPath: root, Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	body := "# Proposed\n\n## Goals\n- Ship\n"
	id, err := db.InsertProposal(store.Proposal{
		OrchestratorID: "orch-abcdef01", ProjectPath: root,
		Body: body, Display: "plan", Status: "pending",
	})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{ConfigDir: cfg, SessionID: "sess", DB: db, CWD: root})
	m.openRoot = root
	m.orchLiveID = "orch-abcdef01"
	m.screen = scrPlan
	m.focus = focusChat
	m.proposals = []store.Proposal{{ID: id, ProjectPath: root, Body: body, Status: "pending"}}
	m.rebuildRows()

	// a in view mode enters insert mode without accepting.
	m.onKey(tea.KeyPressMsg{Text: "a"})
	if !m.chatInsert {
		t.Fatal("a should enter insert mode even with a pending proposal")
	}
	pending, err := db.PendingProposals(root)
	if err != nil || len(pending) != 1 {
		t.Fatalf("a accepted the proposal: %v %+v", err, pending)
	}

	// Esc to view mode, then Enter does NOT accept from chat view.
	m.onKey(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.onKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	pending, err = db.PendingProposals(root)
	if err != nil || len(pending) != 1 {
		t.Fatalf("Enter in chat view accepted the proposal: %v %+v", err, pending)
	}

	// Acceptance must come from the work pane, e.g. selecting the plan row and pressing a.
	m.focus = focusWork
	m.rebuildRows()
	m.onKey(tea.KeyPressMsg{Text: "a"})
	doc, err := plan.Load(root)
	if err != nil || !strings.Contains(doc.Body, "# Proposed") {
		t.Fatalf("a on work pane did not accept proposal: %v %q", err, doc.Body)
	}
}

func TestModifiedKeysAndPaletteModes(t *testing.T) {
	ctrlC := tea.KeyPressMsg{Code: 'c', Text: "c", Mod: tea.ModCtrl}
	shiftCopy := tea.KeyPressMsg{Code: 'c', Text: "C", Mod: tea.ModCtrl | tea.ModShift}
	if got := keyOf(ctrlC); got != "ctrl+c" {
		t.Fatalf("ctrl+c = %q", got)
	}
	if got := keyOf(shiftCopy); got != "ctrl+shift+c" {
		t.Fatalf("ctrl+shift+c = %q", got)
	}

	m := New(Config{SessionID: "sess"})
	m.togglePalette()
	if m.palette.insert || m.palette.items[0].key != "settings" {
		t.Fatalf("unsafe palette default: %+v", m.palette)
	}
	m.onKey(tea.KeyPressMsg{Text: "j"})
	if m.palette.sel != 1 {
		t.Fatalf("view j selected %d", m.palette.sel)
	}
	m.onKey(tea.KeyPressMsg{Text: "i"})
	m.onKey(tea.KeyPressMsg{Text: "j"})
	m.onKey(tea.KeyPressMsg{Text: "é"})
	if m.palette.query != "jé" {
		t.Fatalf("query %q", m.palette.query)
	}
	m.onKey(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.palette.query != "j" {
		t.Fatalf("unicode backspace %q", m.palette.query)
	}
	m.onKey(tea.KeyPressMsg{Code: tea.KeyEsc})
	if !m.palette.active || m.palette.insert {
		t.Fatal("first esc should return palette to view mode")
	}
	m.onKey(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.palette.active {
		t.Fatal("second esc should close palette")
	}
	if !fuzzyMatch("mé", "México") {
		t.Fatal("unicode fuzzy match failed")
	}

	db := openDB(t, t.TempDir())
	m = New(Config{ConfigDir: t.TempDir(), SessionID: "sess", DB: db})
	m.palette.active = true
	if cmd := m.onKey(ctrlC); cmd == nil {
		t.Fatal("ctrl+c did not quit behind the palette")
	}
}

func reviewChats(n int) []store.Chat {
	var out []store.Chat
	for i := 0; i < n; i++ {
		role := "orchestrator"
		if i%2 == 0 {
			role = "user"
		}
		out = append(out, store.Chat{ID: int64(i + 1), Role: role, Body: fmt.Sprintf("line-%02d **bold**", i)})
	}
	return out
}

func TestMouseRegionsSplit(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.width, m.height = 100, 24
	m.screen = scrPlan
	m.openRoot = "/tmp"
	m.View()
	if len(m.mouseRegions) != 2 {
		t.Fatalf("expected 2 regions (plan, chat) in split, got %d", len(m.mouseRegions))
	}
	if m.mouseRegions[0].kind != mouseScrollPlan {
		t.Fatal("first region should be the work/plan pane")
	}
	if m.mouseRegions[1].kind != mouseScrollChat {
		t.Fatal("second region should be the chat pane")
	}
}

func TestMouseRegionsStacked(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.width, m.height = 60, 24
	m.screen = scrPlan
	m.openRoot = "/tmp"
	m.View()
	if len(m.mouseRegions) != 2 {
		t.Fatalf("expected 2 regions in stacked, got %d", len(m.mouseRegions))
	}
	// Chat region should start after the separator row (topH + 1).
	chatReg := m.mouseRegions[1]
	if chatReg.y < 10 {
		t.Fatalf("chat region y=%d is too low; should start after separator", chatReg.y)
	}
	if chatReg.kind != mouseScrollChat {
		t.Fatal("second region should be chat")
	}
}

func TestMouseClickTranscriptStartsSelection(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.width, m.height = 100, 24
	m.screen = scrPlan
	m.openRoot = "/tmp"
	m.chats = reviewChats(10)
	m.View()
	// Click at a point inside the chat transcript.
	transcriptY, _, ok := m.chatTranscriptArea()
	if !ok {
		t.Fatal("no chat transcript area")
	}
	m.mouseClick(50, transcriptY+2, tea.MouseLeft)
	if !m.selState.pressed {
		t.Fatal("click on transcript should set pressed=true")
	}
	if m.selState.active {
		t.Fatal("click alone should not activate selection (needs drag)")
	}
	if m.chatInsert {
		t.Fatal("click on transcript should keep chatInsert=false")
	}
}

func TestMouseClickChatOutsideTranscriptFocusesAndInserts(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.width, m.height = 100, 24
	m.screen = scrPlan
	m.openRoot = "/tmp"
	m.chats = reviewChats(4)
	m.View()
	// Click on the separator area (below transcript).
	transcriptY, transcriptH, ok := m.chatTranscriptArea()
	if !ok {
		t.Fatal("no chat transcript area")
	}
	separatorY := transcriptY + transcriptH + 1
	m.mouseClick(50, separatorY, tea.MouseLeft)
	if !m.chatInsert {
		t.Fatal("click outside transcript should enter insert mode")
	}
	if m.selState.pressed {
		t.Fatal("click outside transcript should not set pressed")
	}
}

func TestMouseDragSelection(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.width, m.height = 100, 24
	m.screen = scrPlan
	m.openRoot = "/tmp"
	m.chats = reviewChats(20)
	m.View()
	transcriptY, _, ok := m.chatTranscriptArea()
	if !ok {
		t.Fatal("no chat transcript area")
	}
	// Press at line, drag down a bit.
	m.mouseClick(50, transcriptY+2, tea.MouseLeft)
	vStart := m.selState.vStart
	m.mouseMotion(50, transcriptY+5, tea.MouseLeft)
	if !m.selState.dragging {
		t.Fatal("motion should set dragging=true")
	}
	if !m.selState.active {
		t.Fatal("motion activate selection")
	}
	if m.selState.vEnd <= vStart {
		t.Fatalf("vEnd %d should be > vStart %d after drag down", m.selState.vEnd, vStart)
	}
}

func TestMouseReleaseFinalizesSelection(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.width, m.height = 100, 24
	m.screen = scrPlan
	m.openRoot = "/tmp"
	m.chats = reviewChats(20)
	m.View()
	transcriptY, _, ok := m.chatTranscriptArea()
	if !ok {
		t.Fatal("no chat transcript area")
	}
	m.mouseClick(50, transcriptY+2, tea.MouseLeft)
	m.mouseMotion(50, transcriptY+6, tea.MouseLeft)
	cmd := m.mouseRelease(50, transcriptY+6, 0) // release button may be 0
	if cmd == nil {
		t.Fatal("release after drag should return a command (auto-copy)")
	}
	if !m.selState.active {
		t.Fatal("after drag + release, selection should stay active")
	}
	if m.chatInsert {
		t.Fatal("after drag, should not be in insert mode")
	}
	// Click without drag returns input.Focus() and enters insert mode.
	m.mouseClick(50, transcriptY+2, tea.MouseLeft)
	m.mouseRelease(50, transcriptY+2, 0)
	if !m.chatInsert {
		t.Fatal("click without drag should enter insert mode")
	}
	if m.selState.active {
		t.Fatal("click without drag should clear selection")
	}
	if m.selState.pressed {
		t.Fatal("click without drag should clear pressed state")
	}
}

func TestClipboardMsgUpdatesNote(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.note = ""
	// Error sets note to error message.
	_, cmd := m.Update(clipboardMsg{label: "selection", err: io.EOF})
	if cmd != nil {
		t.Fatal("clipboardMsg should not produce a cmd")
	}
	if !strings.Contains(m.note, "EOF") {
		t.Fatalf("expected error note, got %q", m.note)
	}
	// Success with label sets note.
	m.note = ""
	_, cmd = m.Update(clipboardMsg{label: "selection"})
	if cmd != nil {
		t.Fatal("clipboardMsg should not produce cmd")
	}
	if m.note != "selection copied" {
		t.Fatalf("expected 'selection copied', got %q", m.note)
	}
	// Empty label should not change note.
	m.note = "unchanged"
	_, cmd = m.Update(clipboardMsg{label: ""})
	if cmd != nil {
		t.Fatal("clipboardMsg should not produce cmd")
	}
	if m.note != "unchanged" {
		t.Fatalf("empty label should not change note, got %q", m.note)
	}
}

func TestClipboardCommandReturnsClipboardMsg(t *testing.T) {
	cmd := defaultClipboardWriter("test text", "selection")
	if cmd == nil {
		t.Fatal("defaultClipboardWriter should return a command")
	}
	msg := cmd()
	if msg == nil {
		t.Fatal("clipboard command should return a message")
	}
	_, ok := msg.(clipboardMsg)
	if !ok {
		t.Fatalf("expected clipboardMsg, got %T", msg)
	}
}

func TestMouseAutoCopyCapturesSelectedText(t *testing.T) {
	orig := writeClipboard
	defer func() { writeClipboard = orig }()
	var captured string
	writeClipboard = func(text, label string) tea.Cmd {
		captured = text
		return nil
	}

	m := New(Config{SessionID: "sess"})
	m.width, m.height = 100, 24
	m.screen = scrPlan
	m.openRoot = "/tmp"
	m.chats = reviewChats(5)
	m.View()
	transcriptY, _, ok := m.chatTranscriptArea()
	if !ok {
		t.Fatal("no chat transcript area")
	}
	// Click to start selection, then drag, then release.
	m.mouseClick(50, transcriptY+2, tea.MouseLeft)
	m.mouseMotion(50, transcriptY+5, tea.MouseLeft)
	m.mouseRelease(50, transcriptY+5, 0)
	if captured == "" {
		t.Fatal("auto-copy should have captured non-empty selected text")
	}
	if !strings.Contains(captured, "line-") {
		t.Fatalf("captured text should contain chat content, got %q", captured)
	}
}

func TestMouseAutoCopyOnNextClickForX10Terminals(t *testing.T) {
	orig := writeClipboard
	defer func() { writeClipboard = orig }()
	var captured string
	writeClipboard = func(text, label string) tea.Cmd {
		captured = text
		return nil
	}

	m := New(Config{SessionID: "sess"})
	m.width, m.height = 100, 24
	m.screen = scrPlan
	m.openRoot = "/tmp"
	m.chats = reviewChats(5)
	m.View()
	transcriptY, _, ok := m.chatTranscriptArea()
	if !ok {
		t.Fatal("no chat transcript area")
	}
	// Click on transcript to start a selection (no release event).
	m.mouseClick(50, transcriptY+2, tea.MouseLeft)
	m.mouseMotion(50, transcriptY+5, tea.MouseLeft)
	// Next click (the user clicks elsewhere) should finalize and copy.
	m.mouseClick(50, transcriptY+5, tea.MouseLeft)
	if captured == "" {
		t.Fatal("X10 next-click finalization should have captured selected text")
	}
	if !strings.Contains(captured, "line-") {
		t.Fatalf("captured text should contain chat content, got %q", captured)
	}
}

func TestMouseClickWithoutDragSkipsAutoCopy(t *testing.T) {
	orig := writeClipboard
	defer func() { writeClipboard = orig }()
	var captured string
	writeClipboard = func(text, label string) tea.Cmd {
		captured = text
		return nil
	}

	m := New(Config{SessionID: "sess"})
	m.width, m.height = 100, 24
	m.screen = scrPlan
	m.openRoot = "/tmp"
	m.chats = reviewChats(5)
	m.View()
	transcriptY, _, ok := m.chatTranscriptArea()
	if !ok {
		t.Fatal("no chat transcript area")
	}
	// Click without drag.
	m.mouseClick(50, transcriptY+2, tea.MouseLeft)
	m.mouseRelease(50, transcriptY+2, 0)
	if captured != "" {
		t.Fatalf("click without drag should not trigger auto-copy, got %q", captured)
	}
	if !m.chatInsert {
		t.Fatal("click without drag should enter insert mode")
	}
}

func TestMouseClickWithoutDragClearsAndEntersInsert(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.width, m.height = 100, 24
	m.screen = scrPlan
	m.openRoot = "/tmp"
	m.chats = reviewChats(10)
	m.View()
	transcriptY, _, ok := m.chatTranscriptArea()
	if !ok {
		t.Fatal("no chat transcript area")
	}
	m.mouseClick(50, transcriptY+2, tea.MouseLeft)
	m.mouseRelease(50, transcriptY+2, 0)
	if m.selState.active {
		t.Fatal("click without drag should not leave selection active")
	}
	if !m.chatInsert {
		t.Fatal("click without drag should enter insert mode")
	}
}

func TestMouseWorkPaneClickClearsSelection(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.width, m.height = 100, 24
	m.screen = scrPlan
	m.openRoot = "/tmp"
	m.chats = reviewChats(10)
	m.View()
	transcriptY, _, ok := m.chatTranscriptArea()
	if !ok {
		t.Fatal("no chat transcript area")
	}
	// Create a selection first.
	m.mouseClick(50, transcriptY+2, tea.MouseLeft)
	m.mouseMotion(50, transcriptY+5, tea.MouseLeft)
	m.mouseRelease(50, transcriptY+5, 0)
	if !m.selState.active {
		t.Fatal("should have active selection")
	}
	// Click on the work pane.
	m.mouseClick(4, 2, tea.MouseLeft)
	if m.selState.active {
		t.Fatal("work pane click should clear selection")
	}
	if m.focus != focusWork {
		t.Fatal("work pane click should set focus to work")
	}
}

func TestMouseYSelectionCopy(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.width, m.height = 100, 24
	m.screen = scrPlan
	m.openRoot = "/tmp"
	m.chats = reviewChats(10)
	m.View()
	transcriptY, _, ok := m.chatTranscriptArea()
	if !ok {
		t.Fatal("no chat transcript area")
	}
	// Create a selection.
	m.mouseClick(50, transcriptY+2, tea.MouseLeft)
	m.mouseMotion(50, transcriptY+4, tea.MouseLeft)
	m.mouseRelease(50, transcriptY+4, 0)
	if !m.selState.active {
		t.Fatal("should have active selection")
	}
	// Y in chat view mode copies selection.
	m.focus = focusChat
	cmd := m.onKey(tea.KeyPressMsg{Text: "Y"})
	if cmd == nil {
		t.Fatal("Y should return a command with selection active")
	}
	// Without selection, Y copies latest reply.
	m.clearSelection()
	cmd = m.onKey(tea.KeyPressMsg{Text: "Y"})
	if cmd == nil {
		t.Fatal("Y without selection should return command for latest reply")
	}
}

func TestMouseEscClearsSelection(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.width, m.height = 100, 24
	m.screen = scrPlan
	m.openRoot = "/tmp"
	m.chats = reviewChats(10)
	m.View()
	transcriptY, _, ok := m.chatTranscriptArea()
	if !ok {
		t.Fatal("no chat transcript area")
	}
	m.mouseClick(50, transcriptY+2, tea.MouseLeft)
	m.mouseMotion(50, transcriptY+5, tea.MouseLeft)
	m.mouseRelease(50, transcriptY+5, 0)
	if !m.selState.active {
		t.Fatal("should have active selection")
	}
	m.focus = focusChat
	m.onKey(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.selState.active {
		t.Fatal("Esc should clear selection")
	}
}

func TestMouseHighlightSelection(t *testing.T) {
	// Test that given content lines, a selection range, and a yOffset,
	// only the matching visible lines get highlighted.
	m := New(Config{SessionID: "sess"})
	m.chatLines = make([]string, 10) // dummy: selection uses these for bounds
	m.chatLines[0] = "unselected"
	m.chatLines[1] = "selected-a"
	m.chatLines[2] = "selected-b"
	m.chatLines[3] = "unselected"
	m.selState.active = true
	m.selState.vStart = 1
	m.selState.vEnd = 2
	// Viewport with yOffset=0 so visible lines correspond to content lines.
	visible := "line0\nline1\nline2"
	// YOffset 0: visible lines map to content 0..2.
	// Selection lines 1..2 should be highlighted.
	styled := m.highlightSelection(visible)
	parts := strings.Split(styled, "\n")
	if !strings.Contains(parts[1], "\x1b[7m") && !strings.Contains(parts[1], "\x1b[27m") {
		t.Fatalf("line1 should be reverse-highlighted but isn't: %q", parts[1])
	}
	if strings.Contains(parts[0], "\x1b[7m") {
		t.Fatalf("line0 should not be reverse-highlighted: %q", parts[0])
	}
	m.clearSelection()
}

func TestSelectedTextClamp(t *testing.T) {
	lines := []string{"a", "b", "c"}
	if got := selectedText(lines, 0, 1); got != "a\nb" {
		t.Fatalf("forward select: %q", got)
	}
	if got := selectedText(lines, 2, 0); got != "a\nb\nc" {
		t.Fatalf("reverse select: %q", got)
	}
	if got := selectedText(nil, 0, 0); got != "" {
		t.Fatalf("empty lines: %q", got)
	}
	if got := selectedText(lines, -1, 10); got != "a\nb\nc" {
		t.Fatalf("clamped out-of-bounds: %q", got)
	}
	if got := selectedText(lines, 0, 0); got != "a" {
		t.Fatalf("single line: %q", got)
	}
}

func TestSelectedTextTrimTrailing(t *testing.T) {
	lines := []string{"hello  ", "world\t", "  "}
	if got := selectedText(lines, 0, 1); got != "hello\nworld" {
		t.Fatalf("trimmed: %q", got)
	}
}

func TestPaletteInsertArrowNavigation(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.togglePalette()
	// Enter insert mode and filter.
	m.onKey(tea.KeyPressMsg{Text: "i"})
	m.onKey(tea.KeyPressMsg{Text: "s"})
	if m.palette.query != "s" || m.palette.sel != 0 {
		t.Fatalf("after typing filter: query=%q sel=%d", m.palette.query, m.palette.sel)
	}
	// Down arrow should move selection.
	before := m.palette.sel
	m.onKey(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.palette.sel == before {
		t.Fatalf("down should move selection from %d, stayed at %d (query=%q filtered=%d)", before, m.palette.sel, m.palette.query, len(m.filteredPalette()))
	}
	// j in insert mode should type, not navigate.
	m.onKey(tea.KeyPressMsg{Text: "j"})
	if !strings.HasPrefix(m.palette.query, "sj") {
		t.Fatalf("j typed, query=%q (expected sj...)", m.palette.query)
	}
	if m.palette.sel != 0 {
		t.Fatalf("j typed reset sel to 0, got %d", m.palette.sel)
	}
	// Up arrow should move selection.
	m.onKey(tea.KeyPressMsg{Code: tea.KeyBackspace})
	m.onKey(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.palette.query != "" {
		t.Fatalf("query after double backspace=%q", m.palette.query)
	}
	downSel := m.palette.sel
	m.onKey(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.palette.sel == downSel {
		t.Fatalf("up should move selection from %d", downSel)
	}
}

func TestHandleBackspaceGraphemeSafe(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"", ""},
		{"a", ""},
		{"ab", "a"},
		{"日本語", "日本"},
		{"e\u0301", ""},         // combining accent
		{"e\u0301!", "e\u0301"}, // combining accent + char
		{"a\u0301b", "a\u0301"}, // combining accent preserved
		{"😊", ""},               // single emoji
		{"a😊b", "a😊"},           // emoji preserved
		{"👍🏻", ""},              // emoji with Fitzpatrick modifier
		{"a👍🏻b", "a👍🏻"},
	}
	for _, tc := range tests {
		got := handleBackspace(tc.input)
		if got != tc.want {
			t.Errorf("handleBackspace(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestPasteRoutingCursorAndOverlayIsolation(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "note.md"), []byte("note"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(Config{SessionID: "sess"})
	m.openRoot = root
	m.screen = scrPlan
	m.focus = focusChat
	m.chatInsert = true
	m.input.Focus()
	m.input.SetValue("ab")
	m.input.SetCursor(1)
	m.Update(tea.PasteMsg{Content: "λ"})
	if got := m.input.Value(); got != "aλb" {
		t.Fatalf("cursor paste %q", got)
	}

	m.input.SetValue("")
	m.input.CursorEnd()
	m.Update(tea.PasteMsg{Content: "@"})
	if !m.mentionOpen {
		t.Fatal("paste did not refresh mentions")
	}

	m.input.SetValue("draft")
	m.palette.active = true
	m.palette.insert = false
	m.Update(tea.PasteMsg{Content: "hidden"})
	if m.input.Value() != "draft" || m.palette.query != "" {
		t.Fatalf("view palette pasted into hidden state: %q %q", m.input.Value(), m.palette.query)
	}
	m.palette.insert = true
	m.Update(tea.PasteMsg{Content: "j λ\n"})
	if m.input.Value() != "draft" || m.palette.query != "j λ " {
		t.Fatalf("palette paste: input %q query %q", m.input.Value(), m.palette.query)
	}
	m.palette.active = false
	m.help = true
	m.Update(tea.PasteMsg{Content: "hidden"})
	if m.input.Value() != "draft" {
		t.Fatalf("help allowed hidden paste %q", m.input.Value())
	}

	m.help = false
	m.screen = scrInit
	m.input.SetValue("ab")
	m.input.SetCursor(1)
	m.Update(tea.PasteMsg{Content: "λ"})
	if got := m.input.Value(); got != "aλb" {
		t.Fatalf("line input cursor paste %q", got)
	}
}

func TestSettingsInputOriginAndSaveRestoration(t *testing.T) {
	m := New(Config{ConfigDir: t.TempDir(), SessionID: "sess"})
	m.screen = scrPlan
	m.focus = focusChat
	m.chatInsert = true
	m.input.SetValue("draft")
	m.startSettings()
	if m.sett.insert || m.lastScreen != scrPlan || m.lastFocus != focusChat {
		t.Fatalf("settings start: %+v origin %v/%v", m.sett, m.lastScreen, m.lastFocus)
	}
	m.startSettings()
	if m.lastScreen != scrPlan {
		t.Fatalf("reentry overwrote origin %v", m.lastScreen)
	}
	if m.input.Value() != "draft" {
		t.Fatalf("settings cleared draft %q", m.input.Value())
	}

	m.sett.insert = true
	m.onKey(tea.KeyPressMsg{Text: "λ"})
	m.onKey(tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.sett.draft.BaseURL != "λ" {
		t.Fatalf("settings input %q", m.sett.draft.BaseURL)
	}
	m.Update(tea.PasteMsg{Content: " 模型\nx"})
	if m.sett.draft.BaseURL != "λ 模型 x" {
		t.Fatalf("settings paste %q", m.sett.draft.BaseURL)
	}
	m.onKey(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.sett.draft.BaseURL != "λ 模型 " || !utf8.ValidString(m.sett.draft.BaseURL) {
		t.Fatalf("settings backspace %q", m.sett.draft.BaseURL)
	}
	m.settViewKey("esc")
	if m.screen != scrPlan || m.focus != focusChat || m.input.Value() != "draft" {
		t.Fatalf("cancel origin %v/%v draft %q", m.screen, m.focus, m.input.Value())
	}

	m.startSettings()
	m.Update(settingsSaveMsg{ok: true})
	if m.screen != scrPlan || m.focus != focusChat {
		t.Fatalf("save origin %v/%v", m.screen, m.focus)
	}
}

func TestClipboardUsesLatestOrchestratorReply(t *testing.T) {
	chats := []store.Chat{
		{ID: 1, Role: "orchestrator", Body: "old"},
		{ID: 2, Role: "user", Body: "latest user"},
		{ID: 3, Role: "orchestrator", Body: "**new**"},
	}
	if body, ok := latestOrchestratorReply(chats); !ok || body != "**new**" {
		t.Fatalf("latest %q %v", body, ok)
	}
	m := New(Config{SessionID: "sess"})
	m.chats = chats
	m.screen = scrPlan
	m.focus = focusChat
	if cmd := m.onKey(tea.KeyPressMsg{Text: "Y"}); cmd == nil {
		t.Fatal("Y did not issue clipboard command")
	}
	copyKey := tea.KeyPressMsg{Code: 'c', Text: "C", Mod: tea.ModCtrl | tea.ModShift}
	if cmd := m.onKey(copyKey); cmd == nil {
		t.Fatal("ctrl+shift+c did not issue clipboard command")
	}
	m.chats = nil
	if cmd := m.copyLatestReply(); cmd != nil || m.note != "nothing to copy" {
		t.Fatalf("empty copy: %v %q", cmd, m.note)
	}
}

func TestPlanFooterFitsTerminalCellWidth(t *testing.T) {
	m := New(Config{SessionID: "sess"})
	m.goals = []string{"one", "two"}
	m.goalMarks = []string{"done", ""}
	m.orchActivity = "工具"
	m.orchPhase = store.PhaseBuilding
	m.workingTotal = 2
	m.proposalCount = 1
	m.width = 80
	m.screen = scrPlan
	m.openRoot = "/tmp"

	// Work-focus footer: status first, then essential hints survive at 80 cols.
	footer := m.planFooter()
	if !utf8.ValidString(footer) {
		t.Fatalf("invalid UTF-8: %q", footer)
	}
	if lipgloss.Width(footer) > m.width {
		t.Fatalf("footer width %d exceeds %d: %q", lipgloss.Width(footer), m.width, footer)
	}
	// At 80 cols the work hints must survive truncation.
	for _, hint := range []string{"j/k row", "J/K section", "tab chat", "z plan", "enter agent", "n spawn", "q back"} {
		if !strings.Contains(footer, hint) {
			t.Fatalf("work-footer missing hint %q at width %d:\n%q", hint, m.width, footer)
		}
	}

	// Chat insert footer
	m.focus = focusChat
	m.chatInsert = true
	m.width = 80
	footer = m.planFooter()
	if lipgloss.Width(footer) > m.width {
		t.Fatalf("chat-insert footer width %d exceeds %d: %q", lipgloss.Width(footer), m.width, footer)
	}
	for _, hint := range []string{"esc view", "enter send", "tab work", "@ file"} {
		if !strings.Contains(footer, hint) {
			t.Fatalf("chat-insert footer missing hint %q at width %d:\n%q", hint, m.width, footer)
		}
	}

	// Narrow widths: still valid UTF-8 and never wider than the terminal.
	for _, width := range []int{0, 1, 2, 20, 40, 120} {
		m.width = width
		m.focus = focusWork
		m.chatInsert = false
		footer := m.planFooter()
		if !utf8.ValidString(footer) {
			t.Fatalf("invalid UTF-8 at %d: %q", width, footer)
		}
		if got := lipgloss.Width(footer); got > width {
			t.Fatalf("footer width %d exceeds %d: %q", got, width, footer)
		}
	}
}

func TestEffortAttentionStaysOnItsEffort(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, cfg)
	mk := func(id, effort, taskID string) {
		t.Helper()
		path := filepath.Join(root, ".ctrl84", "tasks", taskID+".md")
		if effort != "" {
			path = filepath.Join(root, ".ctrl84", "efforts", effort, "tasks", taskID+".md")
		}
		if err := db.InsertAgent(store.Agent{
			ID: id, SessionID: "sess", ProjectPath: root,
			TaskID: taskID, TaskPath: path, PID: os.Getpid(), Status: "blocked",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.InsertRequest(store.Request{
			AgentID: id, ProjectPath: root, Kind: "command",
			Display: id, Payload: "[]", RuleKey: "cap:git.status",
		}); err != nil {
			t.Fatal(err)
		}
	}
	mk("agent-alpha001", "alpha", "TASK-001")
	mk("agent-beta00001", "beta", "TASK-002")
	mk("agent-legacy001", "", "TASK-003")

	pending, err := db.Pending()
	if err != nil || len(pending) != 3 {
		t.Fatalf("pending %v %+v", err, pending)
	}
	paths, err := db.AgentTaskPaths(pendingAgentIDs(pending))
	if err != nil || len(paths) != 3 {
		t.Fatalf("paths %v %+v", err, paths)
	}

	m := New(Config{ConfigDir: cfg, SessionID: "sess", DB: db, CWD: root})
	m.width = 120
	m.height = 24
	m.openRoot = root
	m.screen = scrPlan
	m.effort = "alpha"
	m.focus = focusWork
	m.pending = pending
	m.taskPaths = paths
	m.efforts = []effort.Info{{ID: "alpha", Name: "alpha"}, {ID: "beta", Name: "beta"}}
	m.rebuildRows()

	attn := m.rowsOf("attention")
	if len(attn) != 1 || !strings.Contains(attn[0].label, "agent-alpha001") {
		t.Fatalf("attention %+v", attn)
	}
	bar := m.statusBarLine()
	if !strings.Contains(bar, "1 attention") {
		t.Fatalf("status bar %q", bar)
	}

	queue := m.renderAttention()
	for _, want := range []string{"alpha  agent-alpha001", "beta  agent-beta00001", "agent-legacy001"} {
		if !strings.Contains(queue, want) {
			t.Fatalf("queue missing %q:\n%s", want, queue)
		}
	}
	if strings.Contains(queue, "legacy  agent-legacy001") {
		t.Fatalf("legacy row named an effort:\n%s", queue)
	}

	list := m.renderRepo()
	for _, want := range []string{"alpha  alpha  1 attention", "beta  beta  1 attention"} {
		if !strings.Contains(list, want) {
			t.Fatalf("effort list missing %q:\n%s", want, list)
		}
	}

	found := false
	for i, row := range m.rows {
		if row.kind == "attention" {
			m.rowIdx = i
			m.statusSection = "attention"
			found = true
		}
	}
	if !found {
		t.Fatal("no attention row")
	}
	m.batch(false)
	if !strings.Contains(m.note, "approved 1") {
		t.Fatalf("note %q", m.note)
	}
	for _, r := range pending {
		got, err := db.GetRequest(r.ID)
		if err != nil {
			t.Fatal(err)
		}
		want := "pending"
		if r.AgentID == "agent-alpha001" {
			want = "approved_once"
		}
		if got.Status != want {
			t.Fatalf("%s status %s", r.AgentID, got.Status)
		}
	}
}

func openDB(t *testing.T, cfg string) *store.Store {
	t.Helper()
	db, err := store.Open(dbPath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
