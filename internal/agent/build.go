package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/thejarx/self-control-84/internal/effort"
	"github.com/thejarx/self-control-84/internal/paths"
	"github.com/thejarx/self-control-84/internal/plan"
	"github.com/thejarx/self-control-84/internal/project"
	"github.com/thejarx/self-control-84/internal/store"
	"github.com/thejarx/self-control-84/internal/task"
)

const (
	failMarker    = "\n\nPrevious attempt failed:\n"
	blockedPrefix = "Blocked on goal: "
	builtLine     = "The plan is built."
	inPlaceToken  = "in-place"
	// InPlaceLine is posted when an effort has no commit to branch from.
	InPlaceLine = "No commit yet, so this effort runs in the project directory."
)

func wantsBuild(body string) bool {
	s := strings.ToLower(strings.TrimSpace(body))
	s = strings.TrimRight(s, ".!")
	switch s {
	case "build", "build it", "start building", "start the build", "go ahead and build", "ship it",
		"let's build", "lets build", "lets go", "let's go", "deploy", "implement", "start":
		return true
	default:
		return strings.Contains(s, "build it") || strings.Contains(s, "start build")
	}
}

func (o *orchestrator) replyBuild() (string, error) {
	out, err := o.beginBuild()
	if err != nil {
		return "", err
	}
	line := "Starting the build."
	returned := out
	switch out {
	case "building":
	case inPlaceToken:
		line = InPlaceLine
		returned = "building"
	default:
		line = out
	}
	if _, err := o.store.AddChatEffort(o.project, o.effort, o.session, "orchestrator", line); err != nil {
		return "", err
	}
	_ = o.store.SetActivity(o.id, "")
	return returned, nil
}

// beginBuild accepts a pending proposal, creates the effort worktree, and sets phase building.
func (o *orchestrator) beginBuild() (string, error) {
	pending, err := o.store.PendingProposals(o.proposalScope())
	if err != nil {
		return "", err
	}
	return StartBuild(o.store, o.project, o.effort, o.id, pending)
}

// advanceBuild creates one task per unfinished goal and queues the dashboard
// to start it. It does not exec the agent binary.
func (o *orchestrator) advanceBuild() error {
	doc, err := plan.LoadPath(o.planFile())
	if err != nil {
		_ = o.store.SetActivity(o.id, "plan error: "+o.red.Scrub(err.Error()))
		return nil
	}
	if !doc.Structured || len(doc.Goals) == 0 {
		_ = o.store.SetActivity(o.id, "awaiting goals")
		return nil
	}
	tasks, err := loadTasksDir(o.tasksDir())
	if err != nil {
		return err
	}
	pcfg, err := project.LoadProject(o.project)
	if err != nil {
		return err
	}
	agentModel := project.ModelConfig{}
	if pcfg.Models.Agent != nil {
		agentModel.Name = pcfg.Models.Agent.Name
		agentModel.BaseURL = pcfg.Models.Agent.BaseURL
	}
	if o.configDir != "" {
		g, err := project.LoadGlobal(o.configDir)
		if err == nil {
			agentModel = project.ResolveModel(g, pcfg, "agent")
		}
	}
	chats, err := o.store.ChatLogEffort(o.project, o.effort, 200)
	if err != nil {
		return err
	}
	active := 0
	for _, tf := range tasks {
		if taskActive(tf.Status) {
			active++
		}
	}
	spawned := false
	// Reconcile orphaned pending tasks: those with no spawn request and no
	// live agent. This can happen when the orchestrator is killed between
	// task creation and spawn insertion, or after a dashboard restart.
	// Insert a fresh spawn request for each orphan so the dashboard will
	// launch it on the next poll.
	for _, tf := range tasks {
		if tf.Status != task.StatusPending {
			continue
		}
		if hasActiveSpawn(o.store, tf.Path) || hasActiveAgent(o.store, tf.Path) {
			continue
		}
		if _, err := o.store.InsertSpawn(o.project, tf.Path); err != nil {
			return err
		}
		spawned = true
		_ = o.store.SetActivity(o.id, "tool:spawn_task")
	}
	allDone := true
	for _, goal := range doc.Goals {
		kind, summary := classifyGoal(goal, tasks)
		switch kind {
		case goalDone:
			continue
		case goalRunning:
			allDone = false
		case goalBlocked:
			allDone = false
			if !chatHas(chats, blockedPrefix+goal) {
				if _, err := o.store.AddChatEffort(o.project, o.effort, o.session, "orchestrator", blockedPrefix+goal); err != nil {
					return err
				}
				chats = append(chats, store.Chat{Role: "orchestrator", Body: blockedPrefix + goal})
			}
		case goalReady, goalRetry:
			allDone = false
			if active >= pcfg.Agent.Parallel {
				continue
			}
			text := goal
			if kind == goalRetry {
				if strings.TrimSpace(summary) == "" {
					summary = "failed"
				}
				text = goal + failMarker + summary
			}
			id, err := NewID()
			if err != nil {
				return err
			}
			tf, err := task.CreateIn(o.tasksDir(), o.effort, text, pcfg.DefaultTraits, id, agentModel.Name, agentModel.BaseURL)
			if err != nil {
				return err
			}
			if _, err := o.store.InsertSpawn(o.project, tf.Path); err != nil {
				return err
			}
			if err := o.store.SetActivity(o.id, "tool:spawn_task"); err != nil {
				return err
			}
			tasks = append(tasks, tf)
			active++
			spawned = true
		}
	}
	if allDone {
		if !chatHas(chats, builtLine) {
			done, total := 0, len(doc.Goals)
			for _, g := range doc.Goals {
				k, _ := classifyGoal(g, tasks)
				if k == goalDone {
					done++
				}
			}
			msg := fmt.Sprintf("%s  %d/%d goals complete — press o or select Review results", builtLine, done, total)
			if _, err := o.store.AddChatEffort(o.project, o.effort, o.session, "orchestrator", msg); err != nil {
				return err
			}
		}
		if err := o.store.SetPhase(o.id, store.PhaseBuilt); err != nil {
			return err
		}
		_ = o.store.SetActivity(o.id, "")
		_ = o.generateCompletion()
		_ = SuggestPermissions(o.store, o.project, o.effort, o.session)
		return nil
	}
	if !spawned {
		activity, _, err := o.store.OrchestratorState(o.id)
		if err != nil {
			return err
		}
		if activity == "tool:spawn_task" {
			return o.store.SetActivity(o.id, "")
		}
	}
	return nil
}

type goalState int

const (
	goalReady goalState = iota
	goalRunning
	goalDone
	goalRetry
	goalBlocked
)

func classifyGoal(goal string, tasks []task.File) (goalState, string) {
	var related []task.File
	prefix := goal + failMarker
	for _, tf := range tasks {
		if tf.Goal == goal || strings.HasPrefix(tf.Goal, prefix) {
			related = append(related, tf)
		}
	}
	// Active tasks outrank done records so a synthetic skip cannot
	// complete a goal while its agent is still running.
	for _, tf := range related {
		if taskActive(tf.Status) {
			return goalRunning, ""
		}
	}
	for _, tf := range related {
		if tf.Status == task.StatusDone {
			return goalDone, ""
		}
	}
	for _, tf := range related {
		if tf.Status == task.StatusFailed && strings.HasPrefix(tf.Goal, prefix) {
			return goalBlocked, tf.Summary
		}
	}
	for _, tf := range related {
		if tf.Status == task.StatusFailed && tf.Goal == goal {
			return goalRetry, tf.Summary
		}
	}
	return goalReady, ""
}

func taskActive(status string) bool {
	switch status {
	case task.StatusPending, task.StatusInProgress, task.StatusBlocked:
		return true
	default:
		return false
	}
}

func chatHas(chats []store.Chat, needle string) bool {
	for _, c := range chats {
		if c.Role == "orchestrator" && strings.Contains(c.Body, needle) {
			return true
		}
	}
	return false
}

func (o *orchestrator) planFile() string {
	if o.effort == "" {
		return filepath.Join(o.project, paths.ProjectMeta, "plan.md")
	}
	return effort.PlanPath(o.project, o.effort)
}

func (o *orchestrator) tasksDir() string {
	if o.effort == "" {
		return paths.TasksDir(o.project)
	}
	return effort.TasksDir(o.project, o.effort)
}

func (o *orchestrator) proposalScope() string {
	if o.effort == "" {
		return o.project
	}
	return effort.Dir(o.project, o.effort)
}

func loadTasks(root string) ([]task.File, error) {
	return loadTasksDir(paths.TasksDir(root))
}

func hasActiveSpawn(st *store.Store, taskPath string) bool {
	spawns, err := st.PendingSpawns("")
	if err != nil {
		return false
	}
	for _, sp := range spawns {
		if sp.TaskPath == taskPath && sp.Status == "pending" {
			return true
		}
	}
	return false
}

func hasActiveAgent(st *store.Store, taskPath string) bool {
	ok, _ := st.ActiveAgentForTask(taskPath)
	return ok
}

func loadTasksDir(dir string) ([]task.File, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []task.File
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		tf, err := task.Load(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, tf)
	}
	return out, nil
}

// RetryGoal resets a blocked goal by removing failed retry task files
// and setting the original task back to pending. A fresh task is created
// when no original task exists.
func RetryGoal(db *store.Store, root, effortID, goalText string) (*task.File, error) {
	tasksDir := effort.TasksDir(root, effortID)
	tasks, err := loadTasksDir(tasksDir)
	if err != nil {
		return nil, err
	}
	prefix := goalText + failMarker
	var original *task.File
	for _, tf := range tasks {
		if tf.Goal == goalText {
			if tf.Status == task.StatusDone {
				return nil, fmt.Errorf("goal is already done")
			}
			if !strings.HasPrefix(tf.Goal, prefix) {
				copy := tf
				original = &copy
			}
		}
	}
	for _, tf := range tasks {
		if strings.HasPrefix(tf.Goal, prefix) {
			_ = os.Remove(tf.Path)
		}
	}
	if original == nil {
		id, err := NewID()
		if err != nil {
			return nil, err
		}
		pcfg, err := project.LoadProject(root)
		if err != nil {
			return nil, err
		}
		created, err := task.CreateIn(tasksDir, effortID, goalText, pcfg.DefaultTraits, id, "", "")
		if err != nil {
			return nil, err
		}
		original = &created
	} else {
		// Generate a fresh agent ID so the next attempt does not collide
		// with the previous agent's primary key.
		newID, err := NewID()
		if err != nil {
			return nil, err
		}
		original.Agent = newID
		original.Status = task.StatusPending
		if err := original.Write(); err != nil {
			return nil, err
		}
	}
	return original, nil
}

// SkipGoal creates a synthetic done task for a goal so classifyGoal
// considers it finished. It returns an error if the goal has active
// (running or pending) tasks.
func SkipGoal(root, effortID, goalText string) error {
	tasksDir := effort.TasksDir(root, effortID)
	tasks, err := loadTasksDir(tasksDir)
	if err != nil {
		return err
	}
	for _, tf := range tasks {
		if tf.Goal == goalText || strings.HasPrefix(tf.Goal, goalText+failMarker) {
			if taskActive(tf.Status) {
				return fmt.Errorf("goal has active tasks — cancel or wait before skipping")
			}
		}
	}
	id, err := NewID()
	if err != nil {
		return err
	}
	tf := task.File{
		ID:        id,
		Title:     titleFromGoal(goalText),
		Status:    task.StatusDone,
		Agent:     id,
		Created:   time.Now().Format("2006-01-02"),
		Effort:    effortID,
		ModelName: "skipped",
		Goal:      goalText,
		Summary:   "Skipped",
		Path:      filepath.Join(tasksDir, id+".md"),
	}
	return tf.Write()
}

func titleFromGoal(goal string) string {
	if len(goal) > 80 {
		return goal[:80]
	}
	return goal
}
