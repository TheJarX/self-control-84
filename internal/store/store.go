// Package store keeps runtime state in SQLite.
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Agent is one running or finished task worker.
type Agent struct {
	ID          string
	SessionID   string
	ProjectPath string
	TaskID      string
	TaskPath    string
	PID         int
	Status      string
	Summary     string
	StartedAt   string
	EndedAt     string
}

// Log is one redacted line.
type Log struct {
	ID      int64
	AgentID string
	TS      string
	Kind    string
	Body    string
}

// Request is a pending or resolved approval.
type Request struct {
	ID          int64
	AgentID     string
	ProjectPath string
	Kind        string
	Display     string
	Payload     string
	RuleKey     string
	Destructive bool
	Status      string
	CreatedAt   string
	ResolvedAt  string
}

// Store is the runtime database.
type Store struct {
	db *sql.DB
}

// Open creates the database file and schema.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func migrate(db *sql.DB) error {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='schema_version'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		_, err := db.Exec(schema)
		return err
	}
	var version int
	if err := db.QueryRow(`SELECT version FROM schema_version`).Scan(&version); err != nil {
		return err
	}
	if version < 2 {
		if _, err := db.Exec(schemaV2); err != nil {
			return err
		}
		if _, err := db.Exec(`UPDATE schema_version SET version = 2`); err != nil {
			return err
		}
		version = 2
	}
	if version < 3 {
		if _, err := db.Exec(schemaV3); err != nil {
			return err
		}
		if _, err := db.Exec(`UPDATE schema_version SET version = 3`); err != nil {
			return err
		}
		version = 3
	}
	if version < 4 {
		var has int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='orchestrators'`).Scan(&has); err != nil {
			return err
		}
		if has == 0 {
			if _, err := db.Exec(schemaV2); err != nil {
				return err
			}
		}
		if _, err := db.Exec(schemaV4); err != nil {
			return err
		}
		if _, err := db.Exec(`UPDATE schema_version SET version = 4`); err != nil {
			return err
		}
		version = 4
	}
	if version < 5 {
		if _, err := db.Exec(schemaV5); err != nil {
			return err
		}
		if _, err := db.Exec(`UPDATE schema_version SET version = 5`); err != nil {
			return err
		}
		version = 5
	}
	if version < 6 {
		if _, err := db.Exec(schemaV6); err != nil {
			return err
		}
		if _, err := db.Exec(`UPDATE schema_version SET version = 6`); err != nil {
			return err
		}
		version = 6
	}
	if version < 7 {
		if _, err := db.Exec(schemaV7); err != nil {
			return err
		}
		if _, err := db.Exec(`UPDATE schema_version SET version = 7`); err != nil {
			return err
		}
		version = 7
	}
	if version < 8 {
		if _, err := db.Exec(schemaV8); err != nil {
			return err
		}
		if _, err := db.Exec(`UPDATE schema_version SET version = 8`); err != nil {
			return err
		}
		version = 8
	}
	if version < 9 {
		if _, err := db.Exec(schemaV9); err != nil {
			return err
		}
		if _, err := db.Exec(`UPDATE schema_version SET version = 9`); err != nil {
			return err
		}
		version = 9
	}
	if version < 10 {
		if _, err := db.Exec(schemaV10); err != nil {
			return err
		}
		if _, err := db.Exec(`UPDATE schema_version SET version = 10`); err != nil {
			return err
		}
	}
	return nil
}

const schema = `
CREATE TABLE schema_version (version INTEGER NOT NULL);
INSERT INTO schema_version (version) VALUES (10);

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

CREATE TABLE log_lines (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  agent_id TEXT NOT NULL REFERENCES agents(id),
  ts TEXT NOT NULL,
  kind TEXT NOT NULL,
  body TEXT NOT NULL
);

CREATE TABLE permission_requests (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  agent_id TEXT NOT NULL REFERENCES agents(id),
  project_path TEXT NOT NULL,
  kind TEXT NOT NULL,
  display TEXT NOT NULL,
  payload TEXT NOT NULL,
  rule_key TEXT NOT NULL DEFAULT '',
  destructive INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  resolved_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE session_grants (
  session_id TEXT NOT NULL,
  project_path TEXT NOT NULL,
  rule_key TEXT NOT NULL,
  PRIMARY KEY (session_id, project_path, rule_key)
);

CREATE INDEX idx_agents_project ON agents(project_path, started_at);
CREATE INDEX idx_requests_status ON permission_requests(status);
CREATE INDEX idx_logs_agent ON log_lines(agent_id, id);

CREATE TABLE orchestrators (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL,
  project_path TEXT NOT NULL,
  pid INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL,
  started_at TEXT NOT NULL,
  ended_at TEXT NOT NULL DEFAULT '',
  activity TEXT NOT NULL DEFAULT '',
  phase TEXT NOT NULL DEFAULT 'planning',
  draft TEXT NOT NULL DEFAULT '',
  effort_id TEXT NOT NULL DEFAULT ''
);

CREATE TABLE chat_messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project_path TEXT NOT NULL,
  session_id TEXT NOT NULL,
  role TEXT NOT NULL,
  body TEXT NOT NULL,
  created_at TEXT NOT NULL,
  consumed INTEGER NOT NULL DEFAULT 0,
  effort_id TEXT NOT NULL DEFAULT ''
);

CREATE TABLE plan_proposals (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  orchestrator_id TEXT NOT NULL,
  project_path TEXT NOT NULL,
  body TEXT NOT NULL,
  display TEXT NOT NULL,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  resolved_at TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_chat_project ON chat_messages(project_path, id);
CREATE INDEX idx_proposals_project ON plan_proposals(project_path, status);

CREATE TABLE project_grants (
  project_path TEXT NOT NULL,
  rule_key TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (project_path, rule_key)
);

CREATE TABLE spawn_requests (
  id INTEGER PRIMARY KEY,
  project_path TEXT NOT NULL,
  task_path TEXT NOT NULL,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE UNIQUE INDEX idx_spawn_task ON spawn_requests(task_path);
CREATE INDEX idx_spawns_project ON spawn_requests(project_path, status);

CREATE TABLE user_questions (
  id INTEGER PRIMARY KEY,
  orchestrator_id TEXT NOT NULL,
  project_path TEXT NOT NULL,
  question TEXT NOT NULL,
  options TEXT NOT NULL,
  answer TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  resolved_at TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_questions_project ON user_questions(project_path, status);

CREATE TABLE permission_suggestions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project_path TEXT NOT NULL,
  effort_id TEXT NOT NULL,
  rule_key TEXT NOT NULL,
  kind TEXT NOT NULL,
  display TEXT NOT NULL,
  payload TEXT NOT NULL,
  cap_id TEXT NOT NULL DEFAULT '',
  traits TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  resolved_at TEXT NOT NULL DEFAULT '',
  UNIQUE(project_path, effort_id, rule_key)
);
`

const schemaV7 = `
ALTER TABLE orchestrators ADD COLUMN effort_id TEXT NOT NULL DEFAULT '';
ALTER TABLE chat_messages ADD COLUMN effort_id TEXT NOT NULL DEFAULT '';
`

const schemaV8 = `
CREATE UNIQUE INDEX IF NOT EXISTS idx_spawn_task ON spawn_requests(task_path);
`

const schemaV9 = `
CREATE TABLE IF NOT EXISTS permission_suggestions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project_path TEXT NOT NULL,
  effort_id TEXT NOT NULL,
  rule_key TEXT NOT NULL,
  kind TEXT NOT NULL,
  display TEXT NOT NULL,
  payload TEXT NOT NULL,
  cap_id TEXT NOT NULL DEFAULT '',
  traits TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  resolved_at TEXT NOT NULL DEFAULT '',
  UNIQUE(effort_id, rule_key)
);
`

const schemaV10 = `
DROP TABLE IF EXISTS permission_suggestions;
CREATE TABLE permission_suggestions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project_path TEXT NOT NULL,
  effort_id TEXT NOT NULL,
  rule_key TEXT NOT NULL,
  kind TEXT NOT NULL,
  display TEXT NOT NULL,
  payload TEXT NOT NULL,
  cap_id TEXT NOT NULL DEFAULT '',
  traits TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  resolved_at TEXT NOT NULL DEFAULT '',
  UNIQUE(project_path, effort_id, rule_key)
);
`

const schemaV6 = `
CREATE TABLE user_questions (
  id INTEGER PRIMARY KEY,
  orchestrator_id TEXT NOT NULL,
  project_path TEXT NOT NULL,
  question TEXT NOT NULL,
  options TEXT NOT NULL,
  answer TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  resolved_at TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_questions_project ON user_questions(project_path, status);
`

const schemaV5 = `
ALTER TABLE orchestrators ADD COLUMN draft TEXT NOT NULL DEFAULT '';
`

const schemaV4 = `
ALTER TABLE orchestrators ADD COLUMN activity TEXT NOT NULL DEFAULT '';
ALTER TABLE orchestrators ADD COLUMN phase TEXT NOT NULL DEFAULT 'planning';

CREATE TABLE spawn_requests (
  id INTEGER PRIMARY KEY,
  project_path TEXT NOT NULL,
  task_path TEXT NOT NULL,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE INDEX idx_spawns_project ON spawn_requests(project_path, status);
`

const schemaV3 = `
CREATE TABLE project_grants (
  project_path TEXT NOT NULL,
  rule_key TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (project_path, rule_key)
);
`

const schemaV2 = `
CREATE TABLE orchestrators (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL,
  project_path TEXT NOT NULL,
  pid INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL,
  started_at TEXT NOT NULL,
  ended_at TEXT NOT NULL DEFAULT ''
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

CREATE TABLE plan_proposals (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  orchestrator_id TEXT NOT NULL,
  project_path TEXT NOT NULL,
  body TEXT NOT NULL,
  display TEXT NOT NULL,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  resolved_at TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_chat_project ON chat_messages(project_path, id);
CREATE INDEX idx_proposals_project ON plan_proposals(project_path, status);
`

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// InsertAgent records a new agent.
func (s *Store) InsertAgent(a Agent) error {
	if a.StartedAt == "" {
		a.StartedAt = now()
	}
	_, err := s.db.Exec(`INSERT INTO agents (id, session_id, project_path, task_id, task_path, pid, status, summary, started_at, ended_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.SessionID, a.ProjectPath, a.TaskID, a.TaskPath, a.PID, a.Status, a.Summary, a.StartedAt, a.EndedAt)
	return err
}

// SetAgentStatus updates status and, when ended is true, the end time.
func (s *Store) SetAgentStatus(id, status, summary string, ended bool) error {
	if ended {
		_, err := s.db.Exec(`UPDATE agents SET status = ?, summary = ?, ended_at = ? WHERE id = ?`, status, summary, now(), id)
		return err
	}
	_, err := s.db.Exec(`UPDATE agents SET status = ?, summary = ? WHERE id = ?`, status, summary, id)
	return err
}

// StatusCounts returns how many agents of each status exist in each project.
func (s *Store) StatusCounts() (map[string]map[string]int, error) {
	rows, err := s.db.Query(`SELECT project_path, status, COUNT(*) FROM agents GROUP BY project_path, status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]int{}
	for rows.Next() {
		var project, status string
		var n int
		if err := rows.Scan(&project, &status, &n); err != nil {
			return nil, err
		}
		if out[project] == nil {
			out[project] = map[string]int{}
		}
		out[project][status] = n
	}
	return out, rows.Err()
}

// ListAgents returns the latest agents for a project, oldest first.
func (s *Store) ListAgents(project string, limit int) ([]Agent, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT id, session_id, project_path, task_id, task_path, pid, status, summary, started_at, ended_at
		FROM (SELECT * FROM agents WHERE project_path = ? ORDER BY started_at DESC LIMIT ?)
		ORDER BY started_at ASC`, project, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAgents(rows)
}

// ActiveAgentForTask reports whether an active agent exists for a task path.
func (s *Store) ActiveAgentForTask(taskPath string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM agents WHERE task_path = ? AND status IN ('in_progress', 'blocked', 'pending')`, taskPath).Scan(&n)
	return n > 0, err
}

// SessionAgents returns agents started in one TUI session.
func (s *Store) SessionAgents(session string) ([]Agent, error) {
	rows, err := s.db.Query(`SELECT id, session_id, project_path, task_id, task_path, pid, status, summary, started_at, ended_at
		FROM agents WHERE session_id = ?`, session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAgents(rows)
}

// Reap marks agents failed when their pid is not alive and returns their task paths.
func (s *Store) Reap(alive func(pid int) bool) ([]string, error) {
	rows, err := s.db.Query(`SELECT id, pid, task_path FROM agents WHERE status IN ('in_progress', 'blocked')`)
	if err != nil {
		return nil, err
	}
	type dead struct{ id, task string }
	var gone []dead
	for rows.Next() {
		var id, task string
		var pid int
		if err := rows.Scan(&id, &pid, &task); err != nil {
			rows.Close()
			return nil, err
		}
		if !alive(pid) {
			gone = append(gone, dead{id, task})
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, d := range gone {
		if err := s.SetAgentStatus(d.id, "failed", "", true); err != nil {
			return nil, err
		}
		if err := s.DenyPendingForAgent(d.id); err != nil {
			return nil, err
		}
		paths = append(paths, d.task)
	}
	rows2, err := s.db.Query(`SELECT id, pid FROM orchestrators WHERE status = 'running'`)
	if err != nil {
		return nil, err
	}
	defer rows2.Close()
	var deadOrch []string
	for rows2.Next() {
		var id string
		var pid int
		if err := rows2.Scan(&id, &pid); err != nil {
			return nil, err
		}
		if !alive(pid) {
			deadOrch = append(deadOrch, id)
		}
	}
	if err := rows2.Err(); err != nil {
		return nil, err
	}
	for _, id := range deadOrch {
		if err := s.SetOrchestratorStatus(id, "failed", true); err != nil {
			return nil, err
		}
	}
	return paths, nil
}

// MarkSessionStopped marks unfinished agents in the session as failed.
func (s *Store) MarkSessionStopped(session string) ([]string, error) {
	rows, err := s.db.Query(`SELECT id, task_path FROM agents WHERE session_id = ? AND status IN ('in_progress', 'blocked', 'pending')`, session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	var agentIDs []string
	for rows.Next() {
		var id, p string
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		agentIDs = append(agentIDs, id)
		paths = append(paths, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(`UPDATE agents SET status = 'failed', ended_at = ? WHERE session_id = ? AND status IN ('in_progress', 'blocked', 'pending')`, now(), session); err != nil {
		return nil, err
	}
	for _, id := range agentIDs {
		if err := s.DenyPendingForAgent(id); err != nil {
			return nil, err
		}
	}
	if _, err := s.db.Exec(`UPDATE orchestrators SET status = 'failed', ended_at = ? WHERE session_id = ? AND status = 'running'`, now(), session); err != nil {
		return nil, err
	}
	return paths, nil
}

// AddLog appends a line. The caller redacts the body first.
func (s *Store) AddLog(agentID, kind, body string) error {
	_, err := s.db.Exec(`INSERT INTO log_lines (agent_id, ts, kind, body) VALUES (?, ?, ?, ?)`, agentID, now(), kind, body)
	return err
}

// Logs returns the latest lines, oldest first.
func (s *Store) Logs(agentID string, limit int) ([]Log, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.db.Query(`SELECT id, agent_id, ts, kind, body FROM (
		SELECT * FROM log_lines WHERE agent_id = ? ORDER BY id DESC LIMIT ?
	) ORDER BY id ASC`, agentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Log
	for rows.Next() {
		var l Log
		if err := rows.Scan(&l.ID, &l.AgentID, &l.TS, &l.Kind, &l.Body); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// InsertRequest stores a pending approval and returns its id.
func (s *Store) InsertRequest(r Request) (int64, error) {
	if r.Status == "" {
		r.Status = "pending"
	}
	destr := 0
	if r.Destructive {
		destr = 1
	}
	res, err := s.db.Exec(`INSERT INTO permission_requests (agent_id, project_path, kind, display, payload, rule_key, destructive, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.AgentID, r.ProjectPath, r.Kind, r.Display, r.Payload, r.RuleKey, destr, r.Status, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetRequest loads one request.
func (s *Store) GetRequest(id int64) (Request, error) {
	row := s.db.QueryRow(`SELECT id, agent_id, project_path, kind, display, payload, rule_key, destructive, status, created_at, resolved_at
		FROM permission_requests WHERE id = ?`, id)
	return scanRequest(row)
}

// RequestsByAgent returns all requests for an agent, oldest first.
func (s *Store) RequestsByAgent(agentID string) ([]Request, error) {
	rows, err := s.db.Query(`SELECT id, agent_id, project_path, kind, display, payload, rule_key, destructive, status, created_at, resolved_at
		FROM permission_requests WHERE agent_id = ? ORDER BY id ASC`, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Pending returns unresolved requests, oldest first.
func (s *Store) Pending() ([]Request, error) {
	rows, err := s.db.Query(`SELECT id, agent_id, project_path, kind, display, payload, rule_key, destructive, status, created_at, resolved_at
		FROM permission_requests WHERE status = 'pending' ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AgentTaskPaths returns task_path for each agent id that exists.
func (s *Store) AgentTaskPaths(ids []string) (map[string]string, error) {
	out := make(map[string]string)
	if len(ids) == 0 {
		return out, nil
	}
	holders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		holders[i] = "?"
		args[i] = id
	}
	rows, err := s.db.Query(`SELECT id, task_path FROM agents WHERE id IN (`+strings.Join(holders, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, path string
		if err := rows.Scan(&id, &path); err != nil {
			return nil, err
		}
		out[id] = path
	}
	return out, rows.Err()
}

// Resolve sets a pending request to approved_once, approved_session, or denied.
func (s *Store) Resolve(id int64, status string) error {
	switch status {
	case "approved_once", "approved_session", "denied":
	default:
		return fmt.Errorf("invalid resolution %q", status)
	}
	res, err := s.db.Exec(`UPDATE permission_requests SET status = ?, resolved_at = ? WHERE id = ? AND status = 'pending'`, status, now(), id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("request %d is not pending", id)
	}
	return nil
}

// DenyPendingForAgent marks every pending request for the agent as denied.
func (s *Store) DenyPendingForAgent(agentID string) error {
	_, err := s.db.Exec(`UPDATE permission_requests SET status = 'denied', resolved_at = ? WHERE agent_id = ? AND status = 'pending'`, now(), agentID)
	return err
}

// AddGrant remembers a session grant.
func (s *Store) AddGrant(session, project, key string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO session_grants (session_id, project_path, rule_key) VALUES (?, ?, ?)`, session, project, key)
	return err
}

// AddProjectGrant remembers a grant until it is removed. Quit does not delete it.
func (s *Store) AddProjectGrant(project, key string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO project_grants (project_path, rule_key, created_at) VALUES (?, ?, ?)`, project, key, now())
	return err
}

// ProjectGrants lists grants saved for a project.
func (s *Store) ProjectGrants(project string) ([]string, error) {
	rows, err := s.db.Query(`SELECT rule_key FROM project_grants WHERE project_path = ?`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// Grants lists session grants for one project.
func (s *Store) Grants(session, project string) ([]string, error) {
	rows, err := s.db.Query(`SELECT rule_key FROM session_grants WHERE session_id = ? AND project_path = ?`, session, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// DeleteSession removes session grants.
func (s *Store) DeleteSession(session string) error {
	_, err := s.db.Exec(`DELETE FROM session_grants WHERE session_id = ?`, session)
	return err
}

// Phase values for an orchestrator.
const (
	PhasePlanning      = "planning"
	PhaseAwaitingBuild = "awaiting_build"
	PhaseBuilding      = "building"
	PhaseBuilt         = "built"
)

// Spawn is a request for the dashboard to start a task agent.
type Spawn struct {
	ID          int64
	ProjectPath string
	TaskPath    string
	Status      string
}

// Orchestrator is the long-lived plan agent for one project.
type Orchestrator struct {
	ID          string
	SessionID   string
	ProjectPath string
	PID         int
	Status      string
	Activity    string
	Phase       string
	EffortID    string
}

// Chat is one orchestrator transcript line.
type Chat struct {
	ID          int64
	ProjectPath string
	SessionID   string
	Role        string
	Body        string
	Consumed    bool
}

// Proposal is a plan.md replacement waiting for confirmation.
type Proposal struct {
	ID             int64
	OrchestratorID string
	ProjectPath    string
	Body           string
	Display        string
	Status         string
}

// InsertOrchestrator records a running orchestrator.
func (s *Store) InsertOrchestrator(o Orchestrator) error {
	_, err := s.db.Exec(`INSERT INTO orchestrators (id, session_id, project_path, pid, status, started_at, effort_id) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		o.ID, o.SessionID, o.ProjectPath, o.PID, o.Status, now(), o.EffortID)
	return err
}

// SetOrchestratorStatus updates an orchestrator row.
func (s *Store) SetOrchestratorStatus(id, status string, ended bool) error {
	if ended {
		_, err := s.db.Exec(`UPDATE orchestrators SET status = ?, ended_at = ?, draft = '' WHERE id = ?`, status, now(), id)
		return err
	}
	_, err := s.db.Exec(`UPDATE orchestrators SET status = ? WHERE id = ?`, status, id)
	return err
}

// PreviousOrchestrators returns non-running orchestrators for a project and effort,
// most recent first.
func (s *Store) PreviousOrchestrators(project, effort string) ([]Orchestrator, error) {
	rows, err := s.db.Query(`SELECT id, session_id, project_path, pid, status, activity, phase, effort_id
		FROM orchestrators WHERE project_path = ? AND effort_id = ? AND status != 'running' ORDER BY started_at DESC LIMIT 5`, project, effort)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Orchestrator
	for rows.Next() {
		var o Orchestrator
		if err := rows.Scan(&o.ID, &o.SessionID, &o.ProjectPath, &o.PID, &o.Status, &o.Activity, &o.Phase, &o.EffortID); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// RunningOrchestrator returns the live orchestrator for this session and project.
func (s *Store) RunningOrchestrator(session, project string) (Orchestrator, bool, error) {
	return s.RunningFor(session, project, "")
}

// RunningFor returns the live orchestrator for one effort. An empty effort is the repository-level orchestrator.
func (s *Store) RunningFor(session, project, effort string) (Orchestrator, bool, error) {
	row := s.db.QueryRow(`SELECT id, session_id, project_path, pid, status, activity, phase, effort_id FROM orchestrators
		WHERE session_id = ? AND project_path = ? AND effort_id = ? AND status = 'running' ORDER BY started_at DESC LIMIT 1`, session, project, effort)
	var o Orchestrator
	err := row.Scan(&o.ID, &o.SessionID, &o.ProjectPath, &o.PID, &o.Status, &o.Activity, &o.Phase, &o.EffortID)
	if err == sql.ErrNoRows {
		return Orchestrator{}, false, nil
	}
	if err != nil {
		return Orchestrator{}, false, err
	}
	return o, true, nil
}

// SetActivity stores the status the dashboard shows for this orchestrator.
func (s *Store) SetActivity(id, activity string) error {
	_, err := s.db.Exec(`UPDATE orchestrators SET activity = ? WHERE id = ?`, activity, id)
	return err
}

// SetPhase stores planning, awaiting_build, building, or built.
func (s *Store) SetPhase(id, phase string) error {
	switch phase {
	case PhasePlanning, PhaseAwaitingBuild, PhaseBuilding, PhaseBuilt:
	default:
		return fmt.Errorf("invalid phase %q", phase)
	}
	_, err := s.db.Exec(`UPDATE orchestrators SET phase = ? WHERE id = ?`, phase, id)
	return err
}

// OrchestratorState returns the activity and phase for one orchestrator.
func (s *Store) OrchestratorState(id string) (string, string, error) {
	var activity, phase string
	err := s.db.QueryRow(`SELECT activity, phase FROM orchestrators WHERE id = ?`, id).Scan(&activity, &phase)
	if err != nil {
		return "", "", err
	}
	return activity, phase, nil
}

// InsertSpawn queues a task file for the dashboard to start.
// If a spawn row already exists for this task path and its status is
// not started, it resets the status to pending so the dashboard can
// pick it up again after a crash or restart.
func (s *Store) InsertSpawn(project, taskPath string) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO spawn_requests (project_path, task_path, status, created_at) VALUES (?, ?, 'pending', ?)
		ON CONFLICT(task_path) DO UPDATE SET status = CASE WHEN status = 'started' THEN 'started' ELSE 'pending' END, created_at = excluded.created_at`,
		project, taskPath, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// PendingSpawns lists spawn rows still waiting to be started.
// An empty project returns every pending row.
func (s *Store) PendingSpawns(project string) ([]Spawn, error) {
	q := `SELECT id, project_path, task_path, status FROM spawn_requests WHERE status = 'pending'`
	args := []any{}
	if project != "" {
		q += ` AND project_path = ?`
		args = append(args, project)
	}
	q += ` ORDER BY id ASC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Spawn
	for rows.Next() {
		var sp Spawn
		if err := rows.Scan(&sp.ID, &sp.ProjectPath, &sp.TaskPath, &sp.Status); err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

// Suggestion is a permission-rule proposal generated from approval history.
type Suggestion struct {
	ID          int64
	ProjectPath string
	EffortID    string
	RuleKey     string
	Kind        string // "cap" or "argv"
	Display     string
	Payload     string
	CapID       string
	Traits      string
	Status      string
}

// InsertSuggestion stores a permission suggestion, ignoring duplicates.
func (s *Store) InsertSuggestion(sug Suggestion) (int64, error) {
	if sug.Status == "" {
		sug.Status = "pending"
	}
	res, err := s.db.Exec(`INSERT OR IGNORE INTO permission_suggestions (project_path, effort_id, rule_key, kind, display, payload, cap_id, traits, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sug.ProjectPath, sug.EffortID, sug.RuleKey, sug.Kind, sug.Display, sug.Payload, sug.CapID, sug.Traits, sug.Status, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// PendingSuggestions returns unresolved suggestions for a project scope.
func (s *Store) PendingSuggestions(scope string) ([]Suggestion, error) {
	q := `SELECT id, project_path, effort_id, rule_key, kind, display, payload, cap_id, traits, status FROM permission_suggestions WHERE status = 'pending'`
	args := []any{}
	if scope != "" {
		q += ` AND project_path = ?`
		args = append(args, scope)
	}
	q += ` ORDER BY id ASC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Suggestion
	for rows.Next() {
		var sug Suggestion
		if err := rows.Scan(&sug.ID, &sug.ProjectPath, &sug.EffortID, &sug.RuleKey, &sug.Kind, &sug.Display, &sug.Payload, &sug.CapID, &sug.Traits, &sug.Status); err != nil {
			return nil, err
		}
		out = append(out, sug)
	}
	return out, rows.Err()
}

// ResolveSuggestion marks a suggestion accepted or dismissed.
func (s *Store) ResolveSuggestion(id int64, status string) error {
	switch status {
	case "accepted", "dismissed":
	default:
		return fmt.Errorf("invalid suggestion status %q", status)
	}
	res, err := s.db.Exec(`UPDATE permission_suggestions SET status = ?, resolved_at = ? WHERE id = ? AND status = 'pending'`, status, now(), id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("suggestion %d is not pending", id)
	}
	return nil
}

// ClaimSpawn atomically marks a pending spawn as started and returns true.
// Returns false if the spawn was already claimed by another process.
func (s *Store) ClaimSpawn(id int64) (bool, error) {
	res, err := s.db.Exec(`UPDATE spawn_requests SET status = 'started' WHERE id = ? AND status = 'pending'`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetSpawnStatus sets a spawn row to pending, started, or failed.
func (s *Store) SetSpawnStatus(id int64, status string) error {
	switch status {
	case "pending", "started", "failed":
	default:
		return fmt.Errorf("invalid spawn status %q", status)
	}
	_, err := s.db.Exec(`UPDATE spawn_requests SET status = ? WHERE id = ?`, status, id)
	return err
}

// Question is a multiple-choice prompt from the orchestrator.
type Question struct {
	ID             int64
	OrchestratorID string
	ProjectPath    string
	Question       string
	Options        []string
	Answer         string
	Status         string
}

// InsertQuestion stores a pending question. Options must already be validated by the caller.
func (s *Store) InsertQuestion(q Question) (int64, error) {
	raw, err := json.Marshal(q.Options)
	if err != nil {
		return 0, err
	}
	res, err := s.db.Exec(`INSERT INTO user_questions (orchestrator_id, project_path, question, options, status, created_at) VALUES (?, ?, ?, ?, 'pending', ?)`,
		q.OrchestratorID, q.ProjectPath, q.Question, string(raw), now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetQuestion loads one question.
func (s *Store) GetQuestion(id int64) (Question, error) {
	row := s.db.QueryRow(`SELECT id, orchestrator_id, project_path, question, options, answer, status FROM user_questions WHERE id = ?`, id)
	return scanQuestion(row)
}

// PendingQuestion returns the oldest unanswered question for a project.
func (s *Store) PendingQuestion(project string) (Question, bool, error) {
	row := s.db.QueryRow(`SELECT id, orchestrator_id, project_path, question, options, answer, status FROM user_questions
		WHERE project_path = ? AND status = 'pending' ORDER BY id ASC LIMIT 1`, project)
	q, err := scanQuestion(row)
	if err == sql.ErrNoRows {
		return Question{}, false, nil
	}
	if err != nil {
		return Question{}, false, err
	}
	return q, true, nil
}

// ResolveQuestion marks a pending question answered or denied.
func (s *Store) ResolveQuestion(id int64, status, answer string) error {
	switch status {
	case "answered", "denied":
	default:
		return fmt.Errorf("invalid question status %q", status)
	}
	q, err := s.GetQuestion(id)
	if err != nil {
		return err
	}
	if q.Status != "pending" {
		return fmt.Errorf("question %d is not pending", id)
	}
	if status == "answered" {
		found := false
		for _, opt := range q.Options {
			if opt == answer {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("answer is not one of the options")
		}
	}
	res, err := s.db.Exec(`UPDATE user_questions SET status = ?, answer = ?, resolved_at = ? WHERE id = ? AND status = 'pending'`,
		status, answer, now(), id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("question %d is not pending", id)
	}
	return nil
}

func scanQuestion(sc scanner) (Question, error) {
	var q Question
	var raw string
	err := sc.Scan(&q.ID, &q.OrchestratorID, &q.ProjectPath, &q.Question, &raw, &q.Answer, &q.Status)
	if err != nil {
		return Question{}, err
	}
	if err := json.Unmarshal([]byte(raw), &q.Options); err != nil {
		return Question{}, err
	}
	return q, nil
}

// SetDraft stores the orchestrator's in-progress reply. The caller redacts text first.
func (s *Store) SetDraft(id, text string) error {
	_, err := s.db.Exec(`UPDATE orchestrators SET draft = ? WHERE id = ?`, text, id)
	return err
}

// CommitReply stores a finished transcript line and clears the draft together.
func (s *Store) CommitReply(orchID, project, session, role, body string) error {
	return s.CommitReplyEffort(orchID, project, "", session, role, body)
}

// CommitReplyEffort stores a finished line for one effort and clears the draft.
func (s *Store) CommitReplyEffort(orchID, project, effort, session, role, body string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO chat_messages (project_path, session_id, role, body, created_at, consumed, effort_id) VALUES (?, ?, ?, ?, ?, 0, ?)`,
		project, session, role, body, now(), effort); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE orchestrators SET draft = '' WHERE id = ?`, orchID); err != nil {
		return err
	}
	return tx.Commit()
}

// ChatView returns the visible transcript and the live draft from one snapshot.
func (s *Store) ChatView(project, orchID string, limit int) ([]Chat, string, error) {
	if limit <= 0 {
		limit = 20
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT id, project_path, session_id, role, body, consumed FROM (
		SELECT * FROM chat_messages WHERE project_path = ? AND effort_id = '' AND role IN ('user', 'orchestrator') ORDER BY id DESC LIMIT ?
	) ORDER BY id ASC`, project, limit)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []Chat
	for rows.Next() {
		c, err := scanChat(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	rows.Close()
	var draft string
	if orchID != "" {
		err = tx.QueryRow(`SELECT draft FROM orchestrators WHERE id = ?`, orchID).Scan(&draft)
		if err == sql.ErrNoRows {
			draft = ""
			err = nil
		}
		if err != nil {
			return nil, "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	return out, draft, nil
}

// ChatViewEffort is ChatView for one effort.
func (s *Store) ChatViewEffort(project, effort, orchID string, limit int) ([]Chat, string, error) {
	if limit <= 0 {
		limit = 20
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT id, project_path, session_id, role, body, consumed FROM (
		SELECT * FROM chat_messages WHERE project_path = ? AND effort_id = ? AND role IN ('user', 'orchestrator') ORDER BY id DESC LIMIT ?
	) ORDER BY id ASC`, project, effort, limit)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []Chat
	for rows.Next() {
		c, err := scanChat(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	rows.Close()
	var draft string
	if orchID != "" {
		err = tx.QueryRow(`SELECT draft FROM orchestrators WHERE id = ?`, orchID).Scan(&draft)
		if err == sql.ErrNoRows {
			draft = ""
			err = nil
		}
		if err != nil {
			return nil, "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	return out, draft, nil
}

// AddChat appends a transcript line and returns its id. The caller redacts body first.
func (s *Store) AddChat(project, session, role, body string) (int64, error) {
	return s.AddChatEffort(project, "", session, role, body)
}

// AddChatEffort appends a transcript line for one effort. An empty effort is the repository chat.
func (s *Store) AddChatEffort(project, effort, session, role, body string) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO chat_messages (project_path, session_id, role, body, created_at, consumed, effort_id) VALUES (?, ?, ?, ?, ?, 0, ?)`,
		project, session, role, body, now(), effort)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// NextUnread returns the oldest user or summary line the orchestrator has not handled.
func (s *Store) NextUnread(project string) (Chat, bool, error) {
	return s.NextUnreadEffort(project, "")
}

// NextUnreadEffort returns the oldest unread user or summary line for one effort.
func (s *Store) NextUnreadEffort(project, effort string) (Chat, bool, error) {
	row := s.db.QueryRow(`SELECT id, project_path, session_id, role, body, consumed FROM chat_messages
		WHERE project_path = ? AND effort_id = ? AND consumed = 0 AND role IN ('user', 'summary') ORDER BY id ASC LIMIT 1`, project, effort)
	c, err := scanChat(row)
	if err == sql.ErrNoRows {
		return Chat{}, false, nil
	}
	if err != nil {
		return Chat{}, false, err
	}
	return c, true, nil
}

// ConsumeChat marks a line handled.
func (s *Store) ConsumeChat(id int64) error {
	_, err := s.db.Exec(`UPDATE chat_messages SET consumed = 1 WHERE id = ?`, id)
	return err
}

// ChatLog returns the visible transcript, oldest first.
func (s *Store) ChatLog(project string, limit int) ([]Chat, error) {
	if limit <= 0 {
		limit = 20
	}
	return s.ChatLogEffort(project, "", limit)
}

// ChatLogEffort returns one effort's visible transcript.
func (s *Store) ChatLogEffort(project, effort string, limit int) ([]Chat, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.Query(`SELECT id, project_path, session_id, role, body, consumed FROM (
		SELECT * FROM chat_messages WHERE project_path = ? AND effort_id = ? AND role IN ('user', 'orchestrator') ORDER BY id DESC LIMIT ?
	) ORDER BY id ASC`, project, effort, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Chat
	for rows.Next() {
		c, err := scanChat(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// InsertProposal stores a plan replacement.
func (s *Store) InsertProposal(p Proposal) (int64, error) {
	if p.Status == "" {
		p.Status = "pending"
	}
	res, err := s.db.Exec(`INSERT INTO plan_proposals (orchestrator_id, project_path, body, display, status, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		p.OrchestratorID, p.ProjectPath, p.Body, p.Display, p.Status, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// PendingProposals returns unconfirmed plan replacements.
func (s *Store) PendingProposals(project string) ([]Proposal, error) {
	q := `SELECT id, orchestrator_id, project_path, body, display, status FROM plan_proposals WHERE status = 'pending'`
	args := []any{}
	if project != "" {
		q += ` AND project_path = ?`
		args = append(args, project)
	}
	q += ` ORDER BY id ASC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Proposal
	for rows.Next() {
		p, err := scanProposal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetProposal loads one proposal.
func (s *Store) GetProposal(id int64) (Proposal, error) {
	row := s.db.QueryRow(`SELECT id, orchestrator_id, project_path, body, display, status FROM plan_proposals WHERE id = ?`, id)
	return scanProposal(row)
}

// ResolveProposal sets a pending proposal to approved or denied.
func (s *Store) ResolveProposal(id int64, status string) error {
	switch status {
	case "approved", "denied":
	default:
		return fmt.Errorf("invalid proposal status %q", status)
	}
	res, err := s.db.Exec(`UPDATE plan_proposals SET status = ?, resolved_at = ? WHERE id = ? AND status = 'pending'`, status, now(), id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("proposal %d is not pending", id)
	}
	return nil
}

func scanChat(sc scanner) (Chat, error) {
	var c Chat
	var consumed int
	err := sc.Scan(&c.ID, &c.ProjectPath, &c.SessionID, &c.Role, &c.Body, &consumed)
	c.Consumed = consumed != 0
	return c, err
}

func scanProposal(sc scanner) (Proposal, error) {
	var p Proposal
	err := sc.Scan(&p.ID, &p.OrchestratorID, &p.ProjectPath, &p.Body, &p.Display, &p.Status)
	return p, err
}

type scanner interface {
	Scan(dest ...any) error
}

func scanRequest(sc scanner) (Request, error) {
	var r Request
	var destr int
	err := sc.Scan(&r.ID, &r.AgentID, &r.ProjectPath, &r.Kind, &r.Display, &r.Payload, &r.RuleKey, &destr, &r.Status, &r.CreatedAt, &r.ResolvedAt)
	r.Destructive = destr != 0
	return r, err
}

func scanAgents(rows *sql.Rows) ([]Agent, error) {
	var out []Agent
	for rows.Next() {
		var a Agent
		if err := rows.Scan(&a.ID, &a.SessionID, &a.ProjectPath, &a.TaskID, &a.TaskPath, &a.PID, &a.Status, &a.Summary, &a.StartedAt, &a.EndedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
