// Package agent runs one task against an OpenAI-compatible model.
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/thejarx/self-control-84/internal/diff"
	"github.com/thejarx/self-control-84/internal/executor"
	"github.com/thejarx/self-control-84/internal/model"
	"github.com/thejarx/self-control-84/internal/paths"
	"github.com/thejarx/self-control-84/internal/permissions"
	"github.com/thejarx/self-control-84/internal/plan"
	"github.com/thejarx/self-control-84/internal/project"
	"github.com/thejarx/self-control-84/internal/redact"
	"github.com/thejarx/self-control-84/internal/store"
	"github.com/thejarx/self-control-84/internal/task"
)

const maxResult = 32 * 1024

func (a *runner) buildGoalContext() string {
	// Load the effort plan to include sibling goals.
	planPath := filepath.Join(a.project, ".ctrl84", "efforts", a.task.Effort, "plan.md")
	if a.task.Effort == "" {
		planPath = filepath.Join(a.project, ".ctrl84", "plan.md")
	}
	var siblingInfo string
	if doc, err := plan.LoadPath(planPath); err == nil {
		var others []string
		for _, g := range doc.Goals {
			if g != a.task.Goal {
				others = append(others, "  - "+g)
			}
		}
		if len(others) > 0 {
			siblingInfo = "Other goals in this effort:\n" + strings.Join(others, "\n")
		}
	}
	work := a.work
	if work == a.project {
		work = "project root"
	}
	return fmt.Sprintf(`Task %s: %s
Effort: %s
Workspace: %s
Traits: %s
Project: %s

%s

Your goal:
%s

When you finish, call finish with:
- outcome: what was done
- files: list of files created or modified
- decisions: tradeoffs made
- verification: how you confirmed it works
`,
		a.task.ID, a.task.Title,
		a.task.Effort,
		work,
		strings.Join(a.traits, ", "),
		a.project,
		siblingInfo,
		a.task.Goal)
}

// Options selects the task and the runtime files for one agent process.
type Options struct {
	TaskPath  string
	SessionID string
	DBPath    string
	ConfigDir string
	WorkRoot  string
	Client    *model.Client
}

// Run executes the task until finish, failure, or cancellation.
func Run(ctx context.Context, opt Options) error {
	tf, err := task.Load(opt.TaskPath)
	if err != nil {
		return err
	}
	root, err := project.FindRoot(filepath.Dir(opt.TaskPath))
	if err != nil {
		return err
	}
	pcfg, err := project.LoadProject(root)
	if err != nil {
		return err
	}
	eng, err := permissions.LoadFile(filepath.Join(root, paths.ProjectMeta, "permissions.yaml"))
	if err != nil {
		return err
	}
	client := opt.Client
	if client == nil {
		g, err := project.LoadGlobal(opt.ConfigDir)
		if err != nil {
			return err
		}
		resolved := project.ResolveModel(g, pcfg, "agent")
		client = model.New(resolved.BaseURL, resolved.APIKey, resolved.Name)
	}
	db, err := store.Open(opt.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()

	work := root
	if opt.WorkRoot != "" {
		work = opt.WorkRoot
	}
	a := &runner{
		id:       tf.Agent,
		session:  opt.SessionID,
		project:  root,
		work:     work,
		traits:   tf.Traits,
		task:     tf,
		store:    db,
		engine:   eng,
		exec:     &executor.Executor{Engine: eng, Redact: redact.FromProcess()},
		red:      redact.FromProcess(),
		client:   client,
		maxTurns: pcfg.Agent.MaxTurns,
	}
	if err := db.InsertAgent(store.Agent{
		ID: a.id, SessionID: a.session, ProjectPath: root,
		TaskID: tf.ID, TaskPath: tf.Path, PID: os.Getpid(), Status: task.StatusInProgress,
	}); err != nil {
		return err
	}
	if err := a.setStatus(task.StatusInProgress, nil); err != nil {
		return err
	}
	err = a.loop(ctx)
	if err != nil && !a.finished {
		_ = db.SetAgentStatus(a.id, task.StatusFailed, "", true)
		_ = a.setStatus(task.StatusFailed, nil)
		_ = db.AddLog(a.id, "system", a.scrub(err.Error()))
	}
	return err
}

type runner struct {
	id       string
	session  string
	project  string
	work     string
	traits   []string
	grants   []string
	task     task.File
	store    *store.Store
	engine   *permissions.Engine
	exec     *executor.Executor
	red      *redact.Redactor
	client   *model.Client
	maxTurns int
	finished bool
	summary  string
}

func (a *runner) loop(ctx context.Context) error {
	if err := a.reloadGrants(); err != nil {
		return err
	}
	goalCtx := a.buildGoalContext()
	messages := []model.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: goalCtx},
	}
	for turn := 0; turn < a.maxTurns; turn++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		reply, err := a.client.Complete(ctx, messages, toolDefs)
		if err != nil {
			return err
		}
		messages = append(messages, reply)
		if len(reply.ToolCalls) == 0 {
			_ = a.store.AddLog(a.id, "assistant", a.scrub(reply.Content))
			messages = append(messages, model.Message{Role: "user", Content: "Use the tools to make progress, or call finish when the goal is done."})
			continue
		}
		for _, call := range reply.ToolCalls {
			out, done := a.execTool(ctx, call)
			out = a.scrub(out)
			_ = a.store.AddLog(a.id, "tool", call.Function.Name+": "+out)
			messages = append(messages, model.Message{Role: "tool", ToolCallID: call.ID, Content: out})
			if done {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
	}
	return fmt.Errorf("stopped after %d model turns", a.maxTurns)
}

func (a *runner) execTool(ctx context.Context, call model.ToolCall) (string, bool) {
	switch call.Function.Name {
	case "read_file":
		return a.readFile(ctx, call.Function.Arguments), false
	case "list_dir":
		return a.listDir(ctx, call.Function.Arguments), false
	case "search":
		return a.search(ctx, call.Function.Arguments), false
	case "write_file":
		return a.writeFile(ctx, call.Function.Arguments), false
	case "run_command":
		return a.runCommand(ctx, call.Function.Arguments), false
	case "bash":
		return a.bash(ctx, call.Function.Arguments), false
	case "update_task":
		return a.updateTask(call.Function.Arguments), false
	case "finish":
		out := a.finish(call.Function.Arguments)
		return out, a.finished
	default:
		return "error: unknown tool " + call.Function.Name, false
	}
}

func (a *runner) readFile(ctx context.Context, raw string) string {
	var in struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return "error: " + err.Error()
	}
	abs, ok, err := a.authorize(ctx, "read", in.Path, "read", raw, "")
	if err != nil {
		return "error: " + err.Error()
	}
	if !ok {
		return "denied"
	}
	f, err := os.Open(abs)
	if err != nil {
		return "error: " + err.Error()
	}
	defer f.Close()
	buf := make([]byte, 256<<10)
	n, err := f.Read(buf)
	if n == 0 && err != nil && err != io.EOF {
		return "error: " + err.Error()
	}
	if bytesHasNUL(buf[:n]) {
		return "binary file omitted"
	}
	text := string(buf[:n])
	if n == len(buf) || lineCount(text) > maxWholeReadLines {
		return fmt.Sprintf("%s is too long to read whole. Call search instead.", in.Path)
	}
	return text
}

func (a *runner) listDir(ctx context.Context, raw string) string {
	var in struct {
		Path string `json:"path"`
	}
	if raw == "" || raw == "{}" {
		in.Path = "."
	} else if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return "error: " + err.Error()
	}
	if in.Path == "" {
		in.Path = "."
	}
	abs, ok, err := a.authorize(ctx, "list", in.Path, "list", raw, "")
	if err != nil {
		return "error: " + err.Error()
	}
	if !ok {
		return "denied"
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return "error: " + err.Error()
	}
	var b strings.Builder
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			name += "/"
		}
		b.WriteString(name)
		b.WriteByte('\n')
	}
	if b.Len() == 0 {
		return "(empty)"
	}
	return b.String()
}

func (a *runner) search(ctx context.Context, raw string) string {
	var in struct {
		Query string `json:"query"`
		Path  string `json:"path"`
	}
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return "error: " + err.Error()
	}
	if strings.TrimSpace(in.Query) == "" {
		return "error: query is empty"
	}
	if in.Path == "" {
		in.Path = "."
	}
	abs, ok, err := a.authorize(ctx, "search", in.Path, "search", raw, "")
	if err != nil {
		return "error: " + err.Error()
	}
	if !ok {
		return "denied"
	}
	var hits []string
	err = filepath.WalkDir(abs, func(path string, d os.DirEntry, err error) error {
		if err != nil || len(hits) >= 50 {
			return err
		}
		if d.IsDir() {
			if skipSearchDir(path) {
				return filepath.SkipDir
			}
			return nil
		}
		real, ok := resolveWithin(a.project, path)
		if !ok {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 1<<20 {
			return nil
		}
		b, err := os.ReadFile(real)
		if err != nil || bytesHasNUL(b) {
			return nil
		}
		rel, _ := filepath.Rel(a.project, real)
		for i, line := range strings.Split(string(b), "\n") {
			if strings.Contains(line, in.Query) {
				if len(line) > 200 {
					line = line[:200]
				}
				hits = append(hits, fmt.Sprintf("%s:%d:%s", rel, i+1, line))
				if len(hits) >= 50 {
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		return "error: " + err.Error()
	}
	if len(hits) == 0 {
		return "(no matches)"
	}
	return strings.Join(hits, "\n")
}

func (a *runner) writeFile(ctx context.Context, raw string) string {
	var in struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Old     string `json:"old"`
		New     string `json:"new"`
	}
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return "error: " + err.Error()
	}
	payload, _ := json.Marshal(in)
	abs, rel, _, err := permissions.Resolve(a.work, in.Path)
	if err != nil {
		return "error: " + err.Error()
	}
	if isCtrl84Path(rel) {
		return "denied"
	}
	next := in.Content
	if in.Old != "" {
		before, err := os.ReadFile(abs)
		if err != nil {
			if os.IsNotExist(err) {
				return "error: file does not exist. Pass content to create it."
			}
			return "error: " + err.Error()
		}
		if bytesHasNUL(before) {
			return "binary file omitted"
		}
		replaced, err := applySnippet(string(before), in.Old, in.New)
		if err != nil {
			return "error: " + err.Error()
		}
		next = replaced
	}
	preview := writePreview(abs, next)
	abs, ok, err := a.authorize(ctx, "write", in.Path, "write", string(payload), a.red.Scrub(preview))
	if err != nil {
		return "error: " + err.Error()
	}
	if !ok {
		return "denied"
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "error: " + err.Error()
	}
	if err := os.WriteFile(abs, []byte(next), 0o644); err != nil {
		return "error: " + err.Error()
	}
	return "wrote " + abs
}

// maxWholeReadLines is the largest file read_file returns whole.
// A longer file is left for search, so a later write does not depend on
// the model having copied the file into context.
const maxWholeReadLines = 80

func lineCount(text string) int {
	if text == "" {
		return 0
	}
	n := strings.Count(text, "\n")
	if !strings.HasSuffix(text, "\n") {
		n++
	}
	return n
}

// applySnippet replaces the single occurrence of old with new.
func applySnippet(body, old, new string) (string, error) {
	n := strings.Count(body, old)
	if n == 0 {
		return "", fmt.Errorf("old does not match. Call search and pass an exact substring")
	}
	if n > 1 {
		return "", fmt.Errorf("old matches %d times. Include more surrounding text from search", n)
	}
	return strings.Replace(body, old, new, 1), nil
}

func (a *runner) runCommand(ctx context.Context, raw string) string {
	var in struct {
		Argv []string `json:"argv"`
	}
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return "error: " + err.Error()
	}
	return a.runArgv(ctx, in.Argv, 0)
}

func (a *runner) bash(ctx context.Context, raw string) string {
	var in struct {
		Command string `json:"command"`
		Timeout *int   `json:"timeout"`
	}
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return "error: " + err.Error()
	}
	limit, err := BashTimeout(in.Timeout)
	if err != nil {
		return "error: " + err.Error()
	}
	argv, shell, err := ClassifyBash(in.Command)
	if err != nil {
		return "error: " + err.Error()
	}
	if !shell {
		return a.runArgv(ctx, argv, limit)
	}
	display := a.red.Scrub(strings.TrimSpace(in.Command))
	shellArgv := ShellArgv(in.Command)
	payload, _ := json.Marshal(shellArgv)
	ok, err := a.waitApproval(ctx, "command", display, string(payload), "bash:"+display, ShellDestructive(in.Command))
	if err != nil {
		if ctx.Err() != nil {
			return "error: cancelled"
		}
		return "error: " + err.Error()
	}
	if !ok {
		return "denied"
	}
	runCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	stdout, stderr, code, err := a.exec.Execute(runCtx, a.work, shellArgv)
	if err != nil {
		if runCtx.Err() != nil {
			return "error: timed out"
		}
		return "error: " + err.Error()
	}
	return formatOutput(stdout, stderr, code)
}

func (a *runner) runArgv(ctx context.Context, argv []string, execTimeout time.Duration) string {
	if len(argv) == 0 {
		return "error: argv is empty"
	}
	if err := a.reloadGrants(); err != nil {
		return "error: " + err.Error()
	}
	d, err := a.engine.Evaluate(permissions.Input{
		Project: a.work, Traits: a.traits, Grants: a.grants, Op: "command", Argv: argv,
	})
	if err != nil {
		return "error: " + err.Error()
	}
	display := a.red.Scrub(d.Display)
	if d.Effect != permissions.Allow {
		payload, _ := json.Marshal(argv)
		ok, err := a.waitApproval(ctx, "command", display, string(payload), d.RuleKey, d.Destructive)
		if err != nil {
			if ctx.Err() != nil {
				return "error: cancelled"
			}
			return "error: " + err.Error()
		}
		if !ok {
			return "denied"
		}
	}
	execCtx := ctx
	cancel := func() {}
	if execTimeout > 0 {
		execCtx, cancel = context.WithTimeout(ctx, execTimeout)
	}
	defer cancel()
	stdout, stderr, code, err := a.exec.Execute(execCtx, a.work, argv)
	if err != nil {
		if execCtx.Err() != nil && execTimeout > 0 {
			return "error: timed out"
		}
		if ctx.Err() != nil {
			return "error: cancelled"
		}
		return "error: " + err.Error()
	}
	return formatOutput(stdout, stderr, code)
}

func (a *runner) updateTask(raw string) string {
	var in struct {
		Status string `json:"status"`
		Todos  []struct {
			Text string `json:"text"`
			Done bool   `json:"done"`
		} `json:"todos"`
	}
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return "error: " + err.Error()
	}
	status := a.task.Status
	if in.Status != "" {
		if !task.ValidStatus(in.Status) {
			return "error: unknown status " + in.Status
		}
		if !task.ModelSettableStatus(in.Status) {
			return "error: status " + in.Status + " is owned by ctrl84"
		}
		status = in.Status
	}
	var todos []task.Todo
	if in.Todos != nil {
		for _, item := range in.Todos {
			if strings.TrimSpace(item.Text) == "" {
				continue
			}
			todos = append(todos, task.Todo{Text: item.Text, Done: item.Done})
		}
	}
	if err := a.setStatus(status, todos); err != nil {
		return "error: " + err.Error()
	}
	return "updated " + a.task.ID
}

func (a *runner) finish(raw string) string {
	var in struct {
		Summary string `json:"summary"`
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &in); err != nil {
			return "error: " + err.Error()
		}
	}
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		summary = "done"
	}
	a.task.Summary = summary
	a.summary = summary
	if err := a.setStatus(task.StatusDone, nil); err != nil {
		return "error: " + err.Error()
	}
	if err := a.store.SetAgentStatus(a.id, task.StatusDone, summary, true); err != nil {
		return "error: " + err.Error()
	}
	line := a.scrub(a.task.ID + " " + a.task.Title + ": " + summary)
	if _, err := a.store.AddChatEffort(a.project, a.task.Effort, a.session, "summary", line); err != nil {
		return "error: " + err.Error()
	}
	a.finished = true
	return "finished"
}

func (a *runner) authorize(ctx context.Context, op, path, kind, payload, preview string) (string, bool, error) {
	if err := a.reloadGrants(); err != nil {
		return "", false, err
	}
	d, err := a.engine.Evaluate(permissions.Input{
		Project: a.work, Traits: a.traits, Grants: a.grants, Op: op, Path: path,
	})
	if err != nil {
		return "", false, err
	}
	abs, _, _, err := permissions.Resolve(a.work, path)
	if err != nil {
		return "", false, err
	}
	if d.Effect == permissions.Allow {
		return abs, true, nil
	}
	display := preview
	if display == "" {
		display = a.red.Scrub(d.Display)
	}
	ok, err := a.waitApproval(ctx, kind, display, payload, d.RuleKey, d.Destructive)
	if err != nil || !ok {
		return abs, false, err
	}
	return abs, true, nil
}

func (a *runner) waitApproval(ctx context.Context, kind, display, payload, ruleKey string, destructive bool) (bool, error) {
	if err := a.store.SetAgentStatus(a.id, task.StatusBlocked, a.summary, false); err != nil {
		return false, err
	}
	if err := a.setStatus(task.StatusBlocked, nil); err != nil {
		return false, err
	}
	id, err := a.store.InsertRequest(store.Request{
		AgentID: a.id, ProjectPath: a.project, Kind: kind, Display: display,
		Payload: payload, RuleKey: ruleKey, Destructive: destructive, Status: "pending",
	})
	if err != nil {
		return false, err
	}
	defer func() {
		if !a.finished {
			_ = a.store.SetAgentStatus(a.id, task.StatusInProgress, a.summary, false)
			_ = a.setStatus(task.StatusInProgress, nil)
		}
	}()
	for {
		req, err := a.store.GetRequest(id)
		if err != nil {
			return false, err
		}
		switch req.Status {
		case "pending":
		case "denied":
			return false, nil
		case "approved_once", "approved_session":
			if req.Status == "approved_session" && !destructive && ruleKey != "" {
				if err := a.store.AddGrant(a.session, a.project, ruleKey); err != nil {
					return false, err
				}
				a.grants = append(a.grants, ruleKey)
			}
			return true, nil
		default:
			return false, fmt.Errorf("unexpected approval status %s", req.Status)
		}
		select {
		case <-ctx.Done():
			_ = a.store.Resolve(id, "denied")
			return false, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (a *runner) reloadGrants() error {
	session, err := a.store.Grants(a.session, a.project)
	if err != nil {
		return err
	}
	saved, err := a.store.ProjectGrants(a.project)
	if err != nil {
		return err
	}
	a.grants = append(session, saved...)
	return nil
}

func isCtrl84Path(rel string) bool {
	slash := filepath.ToSlash(rel)
	return slash == ".ctrl84" || strings.HasPrefix(slash, ".ctrl84/")
}

func writePreview(abs, content string) string {
	name := filepath.Base(abs)
	before, err := os.ReadFile(abs)
	if err == nil && diff.IsBinary(before) {
		return diff.Binary(name, len(before)).Body
	}
	old := ""
	if err == nil {
		old = string(before)
	}
	return diff.Text(name, old, content).Body
}

func (a *runner) setStatus(status string, todos []task.Todo) error {
	if todos == nil {
		todos = a.task.Todos
	}
	if err := a.task.SetProgress(status, todos); err != nil {
		return err
	}
	return nil
}

func (a *runner) scrub(s string) string {
	s = a.red.Scrub(s)
	if len(s) > maxResult {
		return s[:maxResult] + "\n[truncated]"
	}
	return s
}

func formatOutput(stdout, stderr string, code int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "exit %d\n", code)
	if stdout != "" {
		b.WriteString(stdout)
		if !strings.HasSuffix(stdout, "\n") {
			b.WriteByte('\n')
		}
	}
	if stderr != "" {
		b.WriteString(stderr)
	}
	if b.Len() == 0 {
		return "(no output)"
	}
	return b.String()
}

func bytesHasNUL(b []byte) bool {
	for _, c := range b {
		if c == 0 {
			return true
		}
	}
	return false
}

const systemPrompt = `You are a task agent inside ctrl84. Complete the goal using only the provided tools.

The working directory for commands is the project root. run_command takes an argv array and does not start a shell. bash runs a shell command with a timeout. A simple command follows the same permission rules as run_command. A command with a pipe, redirect, or other shell syntax asks first.
Before you change an existing file, call search for the text you will edit. Then call write_file with old set to that exact text and new set to the replacement. Do not read the whole file first. Pass content only to create a file or to replace a short one.
Update the task checklist with update_task as you go. Call finish with a short summary when the goal is done.
If a tool result says denied, do not retry that action. Stay inside the project.`

var toolDefs = []map[string]any{
	tool("read_file", "Read a short text file inside the project. A file longer than 80 lines is not returned. Call search instead.", map[string]any{
		"path": map[string]any{"type": "string"},
	}, "path"),
	tool("list_dir", "List one directory inside the project.", map[string]any{
		"path": map[string]any{"type": "string", "description": "Directory path. Defaults to the project root."},
	}),
	tool("search", "Substring search of project text files. Use this to find the text you will change before write_file.", map[string]any{
		"query": map[string]any{"type": "string"},
		"path":  map[string]any{"type": "string"},
	}, "query"),
	tool("write_file", "Create a file, replace a short file, or replace one exact substring. To edit an existing file, call search first and pass old and new. Do not read the whole file. old must match once. content is ignored when old is set.", map[string]any{
		"path":    map[string]any{"type": "string"},
		"content": map[string]any{"type": "string"},
		"old":     map[string]any{"type": "string"},
		"new":     map[string]any{"type": "string"},
	}, "path"),
	tool("run_command", "Run a command as an argv array. There is no shell.", map[string]any{
		"argv": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	}, "argv"),
	tool("bash", "Run a shell command in the work root. timeout is seconds, from 1 to 120, default 30.", map[string]any{
		"command": map[string]any{"type": "string"},
		"timeout": map[string]any{"type": "integer"},
	}, "command"),
	tool("update_task", "Update this task's status and checklist.", map[string]any{
		"status": map[string]any{"type": "string"},
		"todos": map[string]any{"type": "array", "items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text": map[string]any{"type": "string"},
				"done": map[string]any{"type": "boolean"},
			},
		}},
	}),
	tool("finish", "Mark the task done and record a summary.", map[string]any{
		"summary": map[string]any{"type": "string"},
	}, "summary"),
}

func tool(name, desc string, props map[string]any, required ...string) map[string]any {
	schema := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		schema["required"] = required
	}
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        name,
			"description": desc,
			"parameters":  schema,
		},
	}
}
