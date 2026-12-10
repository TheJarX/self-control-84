package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/thejarx/self-control-84/internal/diff"
	"github.com/thejarx/self-control-84/internal/model"
	"github.com/thejarx/self-control-84/internal/paths"
	"github.com/thejarx/self-control-84/internal/permissions"
	"github.com/thejarx/self-control-84/internal/plan"
	"github.com/thejarx/self-control-84/internal/project"
	"github.com/thejarx/self-control-84/internal/redact"
	"github.com/thejarx/self-control-84/internal/store"
	"github.com/thejarx/self-control-84/internal/task"
)

// OrchestratorOptions selects the project a long-lived orchestrator serves.
type OrchestratorOptions struct {
	Project   string
	SessionID string
	DBPath    string
	ConfigDir string
	Client    *model.Client
	ID        string
	Effort    string
}

// RunOrchestrator polls for user messages and task summaries.
func RunOrchestrator(ctx context.Context, opt OrchestratorOptions) error {
	root, err := filepath.Abs(opt.Project)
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
		pcfg, err := project.LoadProject(root)
		if err != nil {
			return err
		}
		resolved := project.ResolveModel(g, pcfg, "orchestrator")
		client = model.New(resolved.BaseURL, resolved.APIKey, resolved.Name)
	}
	db, err := store.Open(opt.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	id := opt.ID
	if id == "" {
		id, err = NewOrchestratorID()
		if err != nil {
			return err
		}
	}
	if err := db.InsertOrchestrator(store.Orchestrator{
		ID: id, SessionID: opt.SessionID, ProjectPath: root, PID: os.Getpid(), Status: "running", EffortID: opt.Effort,
	}); err != nil {
		return err
	}
	o := &orchestrator{
		id: id, session: opt.SessionID, project: root, effort: opt.Effort,
		store: db, engine: eng, red: redact.FromProcess(), client: client, configDir: opt.ConfigDir,
	}
	err = o.loop(ctx)
	if ctx.Err() != nil {
		_ = db.SetOrchestratorStatus(id, "failed", true)
	}
	return err
}

type orchestrator struct {
	id        string
	session   string
	project   string
	store     *store.Store
	engine    *permissions.Engine
	red       *redact.Redactor
	client    *model.Client
	effort    string
	configDir string
}

func (o *orchestrator) loop(ctx context.Context) error {
	// On startup, if a previous orchestrator for this effort was building
	// and there is unfinished work, resume building.
	if err := o.resumeBuildIfNeeded(); err != nil {
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, phase, err := o.store.OrchestratorState(o.id)
		if err != nil {
			return err
		}
		if phase == store.PhaseBuilding {
			if err := o.advanceBuild(); err != nil {
				return err
			}
		}
		msg, ok, err := o.store.NextUnreadEffort(o.project, o.effort)
		if err != nil {
			return err
		}
		if !ok {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
			if err := o.clearTransientActivity(); err != nil {
				return err
			}
			continue
		}
		if err := o.handle(ctx, msg); err != nil {
			return err
		}
		if err := o.store.ConsumeChat(msg.ID); err != nil {
			return err
		}
	}
}

// resumeBuildIfNeeded checks the previous orchestrator for the same effort.
// If it was in building phase and there are pending or in-progress tasks,
// this orchestrator resumes building so unfinished work continues.
func (o *orchestrator) resumeBuildIfNeeded() error {
	rows, err := o.store.PreviousOrchestrators(o.project, o.effort)
	if err != nil {
		return nil
	}
	for _, prev := range rows {
		if prev.Phase != store.PhaseBuilding {
			continue
		}
		// Check for unfinished tasks.
		tasks, err := loadTasksDir(o.tasksDir())
		if err != nil {
			return nil
		}
		hasWork := false
		for _, tf := range tasks {
			if taskActive(tf.Status) || tf.Status == task.StatusPending {
				hasWork = true
				break
			}
		}
		if hasWork {
			return o.store.SetPhase(o.id, store.PhaseBuilding)
		}
	}
	return nil
}

func (o *orchestrator) clearTransientActivity() error {
	activity, phase, err := o.store.OrchestratorState(o.id)
	if err != nil {
		return err
	}
	if activity == "" || activity == "awaiting_build" || activity == "proposal pending" || phase == store.PhaseAwaitingBuild {
		return nil
	}
	if phase == store.PhaseBuilding && strings.HasPrefix(activity, "tool:") {
		return nil
	}
	return o.store.SetActivity(o.id, "")
}

func (o *orchestrator) handle(ctx context.Context, trigger store.Chat) error {
	phase, err := o.phase()
	if err != nil {
		return err
	}
	if phase == store.PhaseAwaitingBuild && trigger.Role == "user" && strings.EqualFold(strings.TrimSpace(trigger.Body), "no") {
		if err := o.store.SetPhase(o.id, store.PhasePlanning); err != nil {
			return err
		}
		return o.store.SetActivity(o.id, "")
	}
	if trigger.Role == "user" && wantsBuild(trigger.Body) {
		_, err := o.replyBuild()
		return err
	}
	// During building, skip summaries and queue user messages.
	// advanceBuild() handles goal tracking; user input is processed after the build completes.
	if phase == store.PhaseBuilding {
		if trigger.Role == "summary" {
			return nil
		}
		pending, _ := o.store.PendingProposals(o.proposalScope())
		if len(pending) > 0 && trigger.Role == "user" {
			return nil
		}
	}
	// During planning, if a proposal is pending and the user sends a new message,
	// auto-deny the pending proposal so the model can incorporate the feedback.
	if phase != store.PhaseBuilding {
		pending, _ := o.store.PendingProposals(o.proposalScope())
		if len(pending) > 0 && trigger.Role == "user" {
			for _, p := range pending {
				_ = o.store.ResolveProposal(p.ID, "denied")
			}
		}
	}
	if err := o.store.SetActivity(o.id, "thinking"); err != nil {
		return err
	}
	history, err := o.store.ChatLogEffort(o.project, o.effort, 40)
	if err != nil {
		return err
	}
	messages := []model.Message{{Role: "system", Content: orchestratorPrompt}}
	for _, line := range history {
		if line.ID == trigger.ID {
			continue
		}
		role := "user"
		if line.Role == "orchestrator" {
			role = "assistant"
		}
		messages = append(messages, model.Message{Role: role, Content: line.Body})
	}
	messages = append(messages, model.Message{Role: "user", Content: o.triggerText(trigger)})
	for step := 0; step < 8; step++ {
		sink := newDraftSink(o, trigger.Role)
		reply, err := o.client.Stream(ctx, messages, orchestratorTools, sink.onDelta)
		if err != nil {
			_ = o.store.SetDraft(o.id, "")
			_ = o.store.SetActivity(o.id, o.red.Scrub(err.Error()))
			return nil
		}
		if err := sink.flush(true); err != nil {
			return err
		}
		messages = append(messages, reply)
		if len(reply.ToolCalls) == 0 {
			return o.keepText(trigger.Role, reply.Content)
		}
		if err := o.store.SetDraft(o.id, ""); err != nil {
			return err
		}
		for _, call := range reply.ToolCalls {
			out, err := o.execTool(ctx, call)
			if err != nil {
				return err
			}
			// After propose_plan is approved or denied, end the turn immediately.
			// Do not feed the result back to the model; that prevents duplicate
			// proposals, plan diffs in chat, and blocks the synchronous loop
			// from advancing the build.
			if call.Function.Name == "propose_plan" && (out == "approved" || out == "denied") {
				return nil
			}
			messages = append(messages, model.Message{Role: "tool", ToolCallID: call.ID, Content: o.red.Scrub(out)})
		}
	}
	return fmt.Errorf("orchestrator stopped after 8 tool rounds")
}

func (o *orchestrator) phase() (string, error) {
	_, phase, err := o.store.OrchestratorState(o.id)
	return phase, err
}

func (o *orchestrator) keepText(triggerRole, content string) error {
	if err := o.store.SetActivity(o.id, ""); err != nil {
		return err
	}
	content = fitChat(strings.TrimSpace(o.red.Scrub(content)))
	if content == "" {
		return o.store.SetDraft(o.id, "")
	}
	role := "orchestrator"
	if triggerRole == "summary" {
		role = "note"
	}
	return o.store.CommitReplyEffort(o.id, o.project, o.effort, o.session, role, content)
}

const draftEvery = 80 * time.Millisecond

type draftSink struct {
	o    *orchestrator
	role string
	acc  strings.Builder
	last time.Time
	live bool
}

func newDraftSink(o *orchestrator, role string) *draftSink {
	return &draftSink{o: o, role: role}
}

func (d *draftSink) onDelta(delta string) error {
	if d == nil || d.role != "user" || delta == "" {
		return nil
	}
	d.acc.WriteString(delta)
	if !d.live {
		if err := d.o.store.SetActivity(d.o.id, ""); err != nil {
			return err
		}
		d.live = true
	}
	return d.flush(false)
}

func (d *draftSink) flush(force bool) error {
	if d == nil || d.role != "user" || !d.live {
		return nil
	}
	if !force && !d.last.IsZero() && time.Since(d.last) < draftEvery {
		return nil
	}
	d.last = time.Now()
	return d.o.store.SetDraft(d.o.id, fitChat(d.o.red.Scrub(d.acc.String())))
}

// chatMaxRunes and chatMaxFenceLines bound a stored chat reply.
// Tool results, propose_plan markdown, and the built-phase completion
// report do not pass through fitChat.
const (
	chatMaxRunes      = 2000
	chatMaxFenceLines = 4
	chatCodeOmitted   = "I can't paste that implementation here. Add it as a goal, then build."
)

// fitChat shortens a chat reply. A fenced block longer than chatMaxFenceLines
// is replaced. A file handoff, or a reply that is only that block, becomes one
// sentence. Any reply still over chatMaxRunes is cut.
func fitChat(content string) string {
	content = strings.TrimSpace(content)
	if content == "" {
		return ""
	}
	trimmed, replaced := omitLongFences(content)
	trimmed = strings.TrimSpace(trimmed)
	if replaced > 0 && leadInLines(trimmed) <= 2 {
		return chatCodeOmitted
	}
	if utf8.RuneCountInString(trimmed) <= chatMaxRunes {
		return trimmed
	}
	cut := strings.TrimSpace(string([]rune(trimmed)[:chatMaxRunes]))
	return cut + "\n\n(truncated)"
}

// omitLongFences copies short fences through. A longer fence becomes one
// omission line. The count is how many fences were removed.
func omitLongFences(content string) (string, int) {
	lines := strings.Split(content, "\n")
	out := make([]string, 0, len(lines))
	replaced := 0
	for i := 0; i < len(lines); {
		mark, ok := openingFence(lines[i])
		if !ok {
			out = append(out, lines[i])
			i++
			continue
		}
		j := i + 1
		for j < len(lines) && !closingFence(lines[j], mark) {
			j++
		}
		end := len(lines)
		body := len(lines) - i - 1
		if j < len(lines) {
			end = j + 1
			body = j - i - 1
		}
		if body > chatMaxFenceLines {
			replaced++
			out = append(out, fmt.Sprintf("(omitted %d lines)", body))
			i = end
			continue
		}
		out = append(out, lines[i:end]...)
		i = end
	}
	return strings.Join(out, "\n"), replaced
}

// leadInLines counts prose lines, skipping blanks and omission notes.
func leadInLines(s string) int {
	n := 0
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "(omitted ") {
			continue
		}
		n++
	}
	return n
}

func openingFence(line string) (string, bool) {
	rest, ok := fenceRest(line)
	if !ok || len(rest) < 3 {
		return "", false
	}
	ch := rest[0]
	if ch != '`' && ch != '~' {
		return "", false
	}
	n := 0
	for n < len(rest) && rest[n] == ch {
		n++
	}
	if n < 3 {
		return "", false
	}
	return rest[:n], true
}

func closingFence(line, mark string) bool {
	rest, ok := fenceRest(line)
	if !ok || !strings.HasPrefix(rest, mark) {
		return false
	}
	for i := 0; i < len(rest); i++ {
		if rest[i] != mark[0] {
			return false
		}
	}
	return true
}

func fenceRest(line string) (string, bool) {
	raw := strings.TrimRight(line, " \t")
	spaces := 0
	for spaces < len(raw) && raw[spaces] == ' ' {
		spaces++
	}
	if spaces > 3 {
		return "", false
	}
	return raw[spaces:], true
}

func (o *orchestrator) execTool(ctx context.Context, call model.ToolCall) (string, error) {
	name := call.Function.Name
	if err := o.store.SetActivity(o.id, "tool:"+name); err != nil {
		return "", err
	}
	switch name {
	case "read_file", "list_dir", "search":
		return o.readTool(name, call.Function.Arguments), nil
	case "propose_plan":
		return o.propose(ctx, call.Function.Arguments)
	case "ask_user_question":
		return o.askUser(ctx, call.Function.Arguments)
	default:
		return "error: unknown tool " + name, nil
	}
}

func (o *orchestrator) askUser(ctx context.Context, raw string) (string, error) {
	var in struct {
		Question string   `json:"question"`
		Options  []string `json:"options"`
	}
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return "error: " + err.Error(), nil
	}
	in.Question = strings.TrimSpace(in.Question)
	var opts []string
	seen := map[string]bool{}
	for _, opt := range in.Options {
		opt = strings.TrimSpace(opt)
		if opt == "" || seen[opt] {
			continue
		}
		seen[opt] = true
		opts = append(opts, opt)
	}
	if in.Question == "" {
		return "error: question is empty", nil
	}
	if len(opts) < 2 || len(opts) > 6 {
		return "error: provide 2 to 6 options", nil
	}
	id, err := o.store.InsertQuestion(store.Question{
		OrchestratorID: o.id, ProjectPath: o.project, Question: in.Question, Options: opts,
	})
	if err != nil {
		return "", err
	}
	_ = o.store.SetActivity(o.id, "tool:ask_user_question")
	for {
		q, err := o.store.GetQuestion(id)
		if err != nil {
			return "", err
		}
		switch q.Status {
		case "answered":
			return q.Answer, nil
		case "denied":
			return "denied", nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (o *orchestrator) readTool(name, raw string) string {
	var in struct {
		Path  string `json:"path"`
		Query string `json:"query"`
	}
	if raw != "" && raw != "{}" {
		if err := json.Unmarshal([]byte(raw), &in); err != nil {
			return "error: " + err.Error()
		}
	}
	op := "read"
	path := in.Path
	switch name {
	case "list_dir":
		op = "list"
		if path == "" {
			path = "."
		}
	case "search":
		op = "search"
		if path == "" {
			path = "."
		}
		if strings.TrimSpace(in.Query) == "" {
			return "error: query is empty"
		}
	}
	d, err := o.engine.Evaluate(permissions.Input{
		Project: o.project, Traits: []string{"Orchestrator"}, Op: op, Path: path,
	})
	if err != nil {
		return "error: " + err.Error()
	}
	if d.Effect != permissions.Allow {
		return "denied"
	}
	abs, _, _, err := permissions.Resolve(o.project, path)
	if err != nil {
		return "error: " + err.Error()
	}
	switch name {
	case "read_file":
		b, err := os.ReadFile(abs)
		if err != nil {
			return "error: " + err.Error()
		}
		if len(b) > 32*1024 {
			b = b[:32*1024]
		}
		return string(b)
	case "list_dir":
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
	default:
		return searchProject(o.project, abs, in.Query)
	}
}

func (o *orchestrator) propose(ctx context.Context, raw string) (string, error) {
	_, phase, err := o.store.OrchestratorState(o.id)
	if err != nil {
		return "", err
	}
	if phase == store.PhaseBuilding {
		return "error: the build is still running. Wait for it to finish before proposing changes.", nil
	}
	pending, err := o.store.PendingProposals(o.proposalScope())
	if err != nil {
		return "", err
	}
	for _, p := range pending {
		_ = o.store.ResolveProposal(p.ID, "denied")
	}
	var in struct {
		Markdown string `json:"markdown"`
	}
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return "", err
	}
	markdown := strings.TrimSpace(in.Markdown)
	if markdown == "" {
		return "error: markdown is empty", nil
	}
	current, _ := plan.LoadPath(o.planFile())
	display := o.red.Scrub(diff.Text("plan.md", current.Body, markdown).Body)
	id, err := o.store.InsertProposal(store.Proposal{
		OrchestratorID: o.id, ProjectPath: o.proposalScope(), Body: markdown, Display: display, Status: "pending",
	})
	if err != nil {
		return "", err
	}
	_ = o.store.SetActivity(o.id, "proposal pending")
	for {
		p, err := o.store.GetProposal(id)
		if err != nil {
			return "", err
		}
		switch p.Status {
		case "approved":
			_ = o.store.SetActivity(o.id, "")
			return "approved", nil
		case "denied":
			_ = o.store.SetActivity(o.id, "")
			return "denied", nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (o *orchestrator) triggerText(c store.Chat) string {
	if c.Role == "summary" {
		return "Task summary:\n" + c.Body + "\n\nStay quiet. Call propose_plan only if the goals should change. Do not write a chat reply."
	}
	return MentionInstruction(o.project, c.Body)
}

func searchProject(root, abs, query string) string {
	var hits []string
	_ = filepath.WalkDir(abs, func(path string, d os.DirEntry, err error) error {
		if err != nil || len(hits) >= 20 || d.IsDir() {
			if d != nil && d.IsDir() && skipSearchDir(path) {
				return filepath.SkipDir
			}
			return nil
		}
		real, ok := resolveWithin(root, path)
		if !ok {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 1<<20 {
			return nil
		}
		b, err := os.ReadFile(real)
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, real)
		for i, line := range strings.Split(string(b), "\n") {
			if strings.Contains(line, query) {
				hits = append(hits, fmt.Sprintf("%s:%d:%s", rel, i+1, line))
				if len(hits) >= 20 {
					break
				}
			}
		}
		return nil
	})
	if len(hits) == 0 {
		return "(no matches)"
	}
	return strings.Join(hits, "\n")
}

const orchestratorPrompt = `You are the orchestrator for one ctrl84 project. You can read the project and propose a new plan.md.
You cannot run commands or write files. You cannot start task agents yourself.
Keep plan.md with a ## Goals list. Call propose_plan only when the goals should change and the build is not running. The user can start a build by telling you "build it" or by pressing the a key on the dashboard. Do not claim that tasks have started. Once the build is running, goal tracking is automatic — do not call propose_plan.
Call ask_user_question when you need the user to pick one of a few options.
When the user writes to you, answer briefly.
When the user asks you to create or change a file, call propose_plan with that goal. Do not paste the file, a snippet, or instructions for them to create it.
When you are given a task summary, stay quiet unless the goals should change.
If a message lists paths to read, call read_file on each of those paths before you answer.`

var orchestratorTools = []map[string]any{
	tool("read_file", "Read a text file inside the project.", map[string]any{
		"path": map[string]any{"type": "string"},
	}, "path"),
	tool("list_dir", "List one directory inside the project.", map[string]any{
		"path": map[string]any{"type": "string"},
	}),
	tool("search", "Substring search of project text files.", map[string]any{
		"query": map[string]any{"type": "string"},
		"path":  map[string]any{"type": "string"},
	}, "query"),
	tool("propose_plan", "Propose a full replacement of plan.md. The user must confirm before it is saved.", map[string]any{
		"markdown": map[string]any{"type": "string"},
	}, "markdown"),
	tool("ask_user_question", "Ask the user to pick one option. The dashboard shows the choices. Do not use this for plan approval.", map[string]any{
		"question": map[string]any{"type": "string"},
		"options":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	}, "question", "options"),
}
