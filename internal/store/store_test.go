package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestRequestsGrantsAndReap(t *testing.T) {
	s := openTest(t)
	err := s.InsertAgent(Agent{
		ID: "agent-aaaaaaaa", SessionID: "sess", ProjectPath: "/proj",
		TaskID: "TASK-001", TaskPath: "/proj/.ctrl84/tasks/TASK-001.md", PID: 1, Status: "in_progress",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddLog("agent-aaaaaaaa", "tool", "hello"); err != nil {
		t.Fatal(err)
	}
	logs, err := s.Logs("agent-aaaaaaaa", 10)
	if err != nil || len(logs) != 1 || logs[0].Body != "hello" {
		t.Fatalf("%v %+v", err, logs)
	}
	id, err := s.InsertRequest(Request{
		AgentID: "agent-aaaaaaaa", ProjectPath: "/proj", Kind: "command",
		Display: "echo", Payload: `["echo"]`, RuleKey: "argv:echo", Status: "pending",
	})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := s.Pending()
	if err != nil || len(pending) != 1 || pending[0].ID != id {
		t.Fatalf("%v %+v", err, pending)
	}
	if err := s.Resolve(id, "approved_session"); err != nil {
		t.Fatal(err)
	}
	if err := s.Resolve(id, "denied"); err == nil {
		t.Fatal("expected second resolve to fail")
	}
	if err := s.AddGrant("sess", "/proj", "argv:echo"); err != nil {
		t.Fatal(err)
	}
	grants, err := s.Grants("sess", "/proj")
	if err != nil || len(grants) != 1 {
		t.Fatalf("%v %v", err, grants)
	}
	if err := s.DeleteSession("sess"); err != nil {
		t.Fatal(err)
	}
	grants, err = s.Grants("sess", "/proj")
	if err != nil || len(grants) != 0 {
		t.Fatalf("grants left: %v", grants)
	}
	if _, err := s.Reap(func(pid int) bool { return false }); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListAgents("/proj", 10)
	if err != nil || list[0].Status != "failed" {
		t.Fatalf("%v %+v", err, list)
	}
}

func TestMigrateV2KeepsAgents(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
CREATE TABLE schema_version (version INTEGER NOT NULL);
INSERT INTO schema_version (version) VALUES (2);
CREATE TABLE agents (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL,
  project_path TEXT NOT NULL,
  task_id TEXT NOT NULL,
  task_path TEXT NOT NULL,
  pid INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  started_at TEXT NOT NULL,
  ended_at TEXT NOT NULL DEFAULT ''
);
INSERT INTO agents (id, session_id, project_path, task_id, task_path, status, started_at) VALUES ('agent-old', 's', '/p', 'TASK-001', '/p/t.md', 'done', 't');
`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var version int
	if err := s.db.QueryRow(`SELECT version FROM schema_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 10 {
		t.Fatalf("version %d", version)
	}
	list, err := s.ListAgents("/p", 10)
	if err != nil || len(list) != 1 || list[0].ID != "agent-old" {
		t.Fatalf("%v %+v", err, list)
	}
	if err := s.AddProjectGrant("/p", "cap:git.status"); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertOrchestrator(Orchestrator{ID: "orch-old", SessionID: "s", ProjectPath: "/p", PID: 1, Status: "running"}); err != nil {
		t.Fatal(err)
	}
	activity, phase, err := s.OrchestratorState("orch-old")
	if err != nil || activity != "" || phase != PhasePlanning {
		t.Fatalf("state %q %q %v", activity, phase, err)
	}
	if _, err := s.InsertSpawn("/p", "/p/.ctrl84/tasks/TASK-001.md"); err != nil {
		t.Fatal(err)
	}
}

func TestDraftMigratesAndCommitsWithChat(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
CREATE TABLE schema_version (version INTEGER NOT NULL);
INSERT INTO schema_version (version) VALUES (4);
CREATE TABLE agents (
  id TEXT PRIMARY KEY,
  pid INTEGER NOT NULL DEFAULT 0,
  task_path TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL
);
CREATE TABLE orchestrators (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL,
  project_path TEXT NOT NULL,
  pid INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL,
  started_at TEXT NOT NULL,
  ended_at TEXT NOT NULL DEFAULT '',
  activity TEXT NOT NULL DEFAULT '',
  phase TEXT NOT NULL DEFAULT 'planning'
);
CREATE TABLE chat_messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project_path TEXT NOT NULL,
  session_id TEXT NOT NULL,
  role TEXT NOT NULL,
  body TEXT NOT NULL,
  created_at TEXT NOT NULL,
  consumed INTEGER NOT NULL DEFAULT 0
);
INSERT INTO orchestrators (id, session_id, project_path, pid, status, started_at) VALUES ('orch-v4', 'sess', '/p', 1, 'running', 't');
CREATE TABLE spawn_requests (
  id INTEGER PRIMARY KEY,
  project_path TEXT NOT NULL,
  task_path TEXT NOT NULL,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX idx_spawn_task ON spawn_requests(task_path);
`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var version int
	if err := s.db.QueryRow(`SELECT version FROM schema_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 10 {
		t.Fatalf("version %d", version)
	}
	if err := s.SetDraft("orch-v4", "hel"); err != nil {
		t.Fatal(err)
	}
	lines, draft, err := s.ChatView("/p", "orch-v4", 20)
	if err != nil || len(lines) != 0 || draft != "hel" {
		t.Fatalf("view %v %q %v", lines, draft, err)
	}
	if err := s.CommitReply("orch-v4", "/p", "sess", "orchestrator", "hello"); err != nil {
		t.Fatal(err)
	}
	lines, draft, err = s.ChatView("/p", "orch-v4", 20)
	if err != nil || draft != "" || len(lines) != 1 || lines[0].Body != "hello" || lines[0].Role != "orchestrator" {
		t.Fatalf("committed %v %q %v", lines, draft, err)
	}
	if err := s.SetDraft("orch-v4", "stuck"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reap(func(int) bool { return false }); err != nil {
		t.Fatal(err)
	}
	_, draft, err = s.ChatView("/p", "orch-v4", 20)
	if err != nil || draft != "" {
		t.Fatalf("reaped draft %q %v", draft, err)
	}
}

func TestReapDeniesPendingRequests(t *testing.T) {
	s := openTest(t)
	if err := s.InsertAgent(Agent{
		ID: "agent-dead", SessionID: "sess", ProjectPath: "/proj",
		TaskID: "TASK-001", TaskPath: "/proj/t.md", PID: 99999, Status: "blocked",
	}); err != nil {
		t.Fatal(err)
	}
	id, err := s.InsertRequest(Request{
		AgentID: "agent-dead", ProjectPath: "/proj", Kind: "command",
		Display: "echo", Payload: `["echo"]`, Status: "pending",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reap(func(int) bool { return false }); err != nil {
		t.Fatal(err)
	}
	req, err := s.GetRequest(id)
	if err != nil {
		t.Fatal(err)
	}
	if req.Status != "denied" {
		t.Fatalf("status %q", req.Status)
	}
	pending, err := s.Pending()
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending %v %+v", err, pending)
	}
}

func TestMarkSessionStoppedDeniesPendingRequests(t *testing.T) {
	s := openTest(t)
	if err := s.InsertAgent(Agent{
		ID: "agent-stop", SessionID: "sess-stop", ProjectPath: "/proj",
		TaskID: "TASK-001", TaskPath: "/proj/t.md", PID: 1, Status: "blocked",
	}); err != nil {
		t.Fatal(err)
	}
	id, err := s.InsertRequest(Request{
		AgentID: "agent-stop", ProjectPath: "/proj", Kind: "command",
		Display: "echo", Payload: `["echo"]`, Status: "pending",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkSessionStopped("sess-stop"); err != nil {
		t.Fatal(err)
	}
	req, err := s.GetRequest(id)
	if err != nil {
		t.Fatal(err)
	}
	if req.Status != "denied" {
		t.Fatalf("status %q", req.Status)
	}
}

func TestFreshAndMigratedHavePermissionSuggestions(t *testing.T) {
	fresh := openTest(t)
	assertSuggestionTable(t, fresh)
	var freshVersion int
	if err := fresh.db.QueryRow(`SELECT version FROM schema_version`).Scan(&freshVersion); err != nil {
		t.Fatal(err)
	}
	if freshVersion != 10 {
		t.Fatalf("fresh version %d", freshVersion)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	// a database stamped 9 without the table, the bug this migration fixes
	_, err = db.Exec(`
CREATE TABLE schema_version (version INTEGER NOT NULL);
INSERT INTO schema_version (version) VALUES (9);
CREATE TABLE agents (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL DEFAULT '',
  project_path TEXT NOT NULL DEFAULT '',
  task_id TEXT NOT NULL DEFAULT '',
  task_path TEXT NOT NULL DEFAULT '',
  pid INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT '',
  summary TEXT NOT NULL DEFAULT '',
  started_at TEXT NOT NULL DEFAULT '',
  ended_at TEXT NOT NULL DEFAULT ''
);
`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	migrated, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	assertSuggestionTable(t, migrated)
	var migratedVersion int
	if err := migrated.db.QueryRow(`SELECT version FROM schema_version`).Scan(&migratedVersion); err != nil {
		t.Fatal(err)
	}
	if migratedVersion != 10 {
		t.Fatalf("migrated version %d", migratedVersion)
	}
}

func assertSuggestionTable(t *testing.T, s *Store) {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='permission_suggestions'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("permission_suggestions table count %d", n)
	}
	if _, err := s.InsertSuggestion(Suggestion{
		ProjectPath: "/p", EffortID: "e", RuleKey: "argv:[\"ls\"]", Kind: "argv",
		Display: "ls", Payload: `["ls"]`, Status: "pending",
	}); err != nil {
		t.Fatal(err)
	}
}

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
