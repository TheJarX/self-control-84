package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/thejarx/self-control-84/internal/effort"

	"github.com/thejarx/self-control-84/internal/plan"
	"github.com/thejarx/self-control-84/internal/project"
	"github.com/thejarx/self-control-84/internal/store"
	"github.com/thejarx/self-control-84/internal/task"
)

func TestAskUserQuestionReturnsTheChoice(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	st := openStore(t)
	if err := st.InsertOrchestrator(store.Orchestrator{
		ID: "orch-abcdef01", SessionID: "sess", ProjectPath: root, Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	o := &orchestrator{id: "orch-abcdef01", session: "sess", project: root, store: st}
	got := make(chan string, 1)
	go func() {
		out, err := o.askUser(context.Background(), `{"question":"Pick one","options":["Alpha","Beta"]}`)
		if err != nil {
			got <- "error: " + err.Error()
			return
		}
		got <- out
	}()
	var id int64
	waitQuestion(t, func() bool {
		q, ok, err := st.PendingQuestion(root)
		if err != nil || !ok {
			return false
		}
		id = q.ID
		return q.Question == "Pick one" && len(q.Options) == 2
	})
	if err := st.ResolveQuestion(id, "answered", "Beta"); err != nil {
		t.Fatal(err)
	}
	select {
	case out := <-got:
		if out != "Beta" {
			t.Fatalf("answer %q", out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ask did not return")
	}
}

func waitQuestion(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func TestAdvanceBuildSpawnsOnceAndStopsAfterSecondFailure(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	if err := plan.Write(root, "# Plan\n\n## Goals\n- Ship one\n- Ship two\n\n## Notes\n"); err != nil {
		t.Fatal(err)
	}
	if err := setParallel(root, 4); err != nil {
		t.Fatal(err)
	}
	st := openStore(t)
	if err := st.InsertOrchestrator(store.Orchestrator{
		ID: "orch-abcdef01", SessionID: "sess", ProjectPath: root, Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPhase("orch-abcdef01", store.PhaseBuilding); err != nil {
		t.Fatal(err)
	}
	o := &orchestrator{id: "orch-abcdef01", session: "sess", project: root, store: st}
	if err := o.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	tasks, err := loadTasks(root)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("tasks %v %v", err, tasks)
	}
	spawns, err := st.PendingSpawns(root)
	if err != nil || len(spawns) != 2 {
		t.Fatalf("spawns %v %+v", err, spawns)
	}
	for _, sp := range spawns {
		if sp.Status != "pending" {
			t.Fatalf("orchestrator started a spawn: %+v", sp)
		}
	}
	if err := o.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	tasks, err = loadTasks(root)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("second poll duplicated: %v %d", err, len(tasks))
	}
	if err := writeStatus(tasks, "Ship one", task.StatusFailed, "disk full"); err != nil {
		t.Fatal(err)
	}
	if err := o.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	tasks, err = loadTasks(root)
	if err != nil || len(tasks) != 3 {
		t.Fatalf("follow-up %v %d", err, len(tasks))
	}
	var follow task.File
	for _, tf := range tasks {
		if strings.HasPrefix(tf.Goal, "Ship one"+failMarker) {
			follow = tf
		}
	}
	if follow.Path == "" || !strings.Contains(follow.Goal, "disk full") {
		t.Fatalf("follow-up goal = %q", follow.Goal)
	}
	if err := o.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	tasks, err = loadTasks(root)
	if err != nil || len(tasks) != 3 {
		t.Fatalf("follow-up duplicated: %d %v", len(tasks), err)
	}
	if err := writeStatus([]task.File{follow}, follow.Goal, task.StatusFailed, "still full"); err != nil {
		t.Fatal(err)
	}
	if err := o.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	tasks, err = loadTasks(root)
	if err != nil || len(tasks) != 3 {
		t.Fatalf("third attempt %d %v", len(tasks), err)
	}
	log, err := st.ChatLog(root, 20)
	if err != nil {
		t.Fatal(err)
	}
	if !chatHas(log, blockedPrefix+"Ship one") {
		t.Fatalf("chat %+v", log)
	}
	if err := o.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	log, err = st.ChatLog(root, 20)
	if err != nil || countBody(log, blockedPrefix+"Ship one") != 1 {
		t.Fatalf("asked more than once: %v %+v", err, log)
	}
}

func TestAdvanceBuildCapsConcurrent(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	if err := plan.Write(root, "# Plan\n\n## Goals\n- One\n- Two\n- Three\n- Four\n\n## Notes\n"); err != nil {
		t.Fatal(err)
	}
	if err := setParallel(root, 2); err != nil {
		t.Fatal(err)
	}
	st := openStore(t)
	if err := st.InsertOrchestrator(store.Orchestrator{
		ID: "orch-abcdef01", SessionID: "sess", ProjectPath: root, Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	o := &orchestrator{id: "orch-abcdef01", session: "sess", project: root, store: st}
	if err := st.SetPhase(o.id, store.PhaseBuilding); err != nil {
		t.Fatal(err)
	}
	if err := o.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	tasks, err := loadTasks(root)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("tasks %d %v", len(tasks), err)
	}
}

func TestParallelCapIsPerProject(t *testing.T) {
	cfg := t.TempDir()
	a := t.TempDir()
	b := t.TempDir()
	for _, root := range []string{a, b} {
		if err := project.Init(root, cfg); err != nil {
			t.Fatal(err)
		}
		if err := plan.Write(root, "# Plan\n\n## Goals\n- One\n- Two\n\n## Notes\n"); err != nil {
			t.Fatal(err)
		}
	}
	st := openStore(t)
	oa := &orchestrator{id: "orch-aaaaaaa1", session: "sess", project: a, store: st}
	ob := &orchestrator{id: "orch-bbbbbbb2", session: "sess", project: b, store: st}
	for _, o := range []*orchestrator{oa, ob} {
		if err := st.InsertOrchestrator(store.Orchestrator{
			ID: o.id, SessionID: "sess", ProjectPath: o.project, Status: "running",
		}); err != nil {
			t.Fatal(err)
		}
		if err := st.SetPhase(o.id, store.PhaseBuilding); err != nil {
			t.Fatal(err)
		}
		if err := o.advanceBuild(); err != nil {
			t.Fatal(err)
		}
	}
	gotA, err := loadTasks(a)
	if err != nil || len(gotA) != 1 {
		t.Fatalf("project A %d %v", len(gotA), err)
	}
	gotB, err := loadTasks(b)
	if err != nil || len(gotB) != 1 {
		t.Fatalf("project B %d %v", len(gotB), err)
	}
	if err := setParallel(a, 2); err != nil {
		t.Fatal(err)
	}
	if err := oa.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	gotA, err = loadTasks(a)
	if err != nil || len(gotA) != 2 {
		t.Fatalf("project A after parallel %d %v", len(gotA), err)
	}
	if err := ob.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	gotB, err = loadTasks(b)
	if err != nil || len(gotB) != 1 {
		t.Fatalf("project B changed %d %v", len(gotB), err)
	}
}

func TestAdvanceBuildDefaultsToOne(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	if err := plan.Write(root, "# Plan\n\n## Goals\n- One\n- Two\n\n## Notes\n"); err != nil {
		t.Fatal(err)
	}
	st := openStore(t)
	if err := st.InsertOrchestrator(store.Orchestrator{
		ID: "orch-abcdef01", SessionID: "sess", ProjectPath: root, Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	o := &orchestrator{id: "orch-abcdef01", session: "sess", project: root, store: st}
	if err := st.SetPhase(o.id, store.PhaseBuilding); err != nil {
		t.Fatal(err)
	}
	if err := o.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	tasks, err := loadTasks(root)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks %d %v", len(tasks), err)
	}
}

func TestTwoEffortsKeepSeparateChats(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	a, err := effort.Create(root, "Fix login")
	if err != nil {
		t.Fatal(err)
	}
	b, err := effort.Create(root, "Epic billing")
	if err != nil {
		t.Fatal(err)
	}
	st := openStore(t)
	if _, err := st.AddChatEffort(root, a.ID, "sess", "summary", "only login"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddChatEffort(root, b.ID, "sess", "user", "only billing"); err != nil {
		t.Fatal(err)
	}
	login, err := st.ChatLogEffort(root, a.ID, 10)
	if err != nil || len(login) != 0 {
		t.Fatalf("summary leaked into login chat %v %+v", err, login)
	}
	unread, ok, err := st.NextUnreadEffort(root, a.ID)
	if err != nil || !ok || unread.Body != "only login" {
		t.Fatalf("login unread %v %v %+v", ok, err, unread)
	}
	other, ok, err := st.NextUnreadEffort(root, b.ID)
	if err != nil || !ok || other.Body != "only billing" {
		t.Fatalf("billing unread %v %v %+v", ok, err, other)
	}
}

func TestBuildItCreatesTheEffortWorktree(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := exec.Command("git", "init")
	run.Dir = root
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	run = exec.Command("git", "add", "README.md")
	run.Dir = root
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v %s", err, out)
	}
	run = exec.Command("git", "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-m", "init")
	run.Dir = root
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v %s", err, out)
	}
	info, err := effort.Create(root, "Fix login")
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.WritePath(effort.PlanPath(root, info.ID), "# Plan\n\n## Goals\n- Ship login\n\n## Notes\n"); err != nil {
		t.Fatal(err)
	}
	st := openStore(t)
	if err := st.InsertOrchestrator(store.Orchestrator{
		ID: "orch-abcdef01", SessionID: "sess", ProjectPath: root, Status: "running", EffortID: info.ID,
	}); err != nil {
		t.Fatal(err)
	}
	o := &orchestrator{id: "orch-abcdef01", session: "sess", project: root, effort: info.ID, store: st}
	out, err := o.replyBuild()
	if err != nil || out != "building" {
		t.Fatalf("build %q %v", out, err)
	}
	if _, err := os.Stat(effort.WorktreePath(root, info.ID)); err != nil {
		t.Fatal(err)
	}
	if err := o.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	tasks, err := loadTasksDir(effort.TasksDir(root, info.ID))
	if err != nil || len(tasks) != 1 || tasks[0].Effort != info.ID {
		t.Fatalf("%v %+v", err, tasks)
	}
	if len(tasks[0].Todos) != 1 || tasks[0].Todos[0].Text != "Ship login" {
		t.Fatalf("todo %+v", tasks[0].Todos)
	}
}

func TestTwoEffortsEachRunOneTask(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	a, err := effort.Create(root, "Fix login")
	if err != nil {
		t.Fatal(err)
	}
	b, err := effort.Create(root, "Epic billing")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a.ID, b.ID} {
		if err := plan.WritePath(effort.PlanPath(root, id), "# Plan\n\n## Goals\n- One\n- Two\n\n## Notes\n"); err != nil {
			t.Fatal(err)
		}
	}
	st := openStore(t)
	oa := &orchestrator{id: "orch-aaaaaaa1", session: "sess", project: root, effort: a.ID, store: st}
	ob := &orchestrator{id: "orch-bbbbbbb2", session: "sess", project: root, effort: b.ID, store: st}
	for _, o := range []*orchestrator{oa, ob} {
		if err := st.InsertOrchestrator(store.Orchestrator{
			ID: o.id, SessionID: "sess", ProjectPath: root, Status: "running", EffortID: o.effort,
		}); err != nil {
			t.Fatal(err)
		}
		if err := st.SetPhase(o.id, store.PhaseBuilding); err != nil {
			t.Fatal(err)
		}
		if err := o.advanceBuild(); err != nil {
			t.Fatal(err)
		}
	}
	gotA, err := loadTasksDir(effort.TasksDir(root, a.ID))
	if err != nil || len(gotA) != 1 {
		t.Fatalf("A %d %v", len(gotA), err)
	}
	gotB, err := loadTasksDir(effort.TasksDir(root, b.ID))
	if err != nil || len(gotB) != 1 {
		t.Fatalf("B %d %v", len(gotB), err)
	}
	if err := setParallel(root, 2); err != nil {
		t.Fatal(err)
	}
	if err := oa.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	if err := ob.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	gotA, _ = loadTasksDir(effort.TasksDir(root, a.ID))
	gotB, _ = loadTasksDir(effort.TasksDir(root, b.ID))
	if len(gotA) != 2 || len(gotB) != 2 {
		t.Fatalf("caps are independent: A %d B %d", len(gotA), len(gotB))
	}
}

func TestBuildItWithoutGitRunsInPlace(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	info, err := effort.Create(root, "Fix login")
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.WritePath(effort.PlanPath(root, info.ID), "# Plan\n\n## Goals\n- Ship login\n\n## Notes\n"); err != nil {
		t.Fatal(err)
	}
	st := openStore(t)
	o := &orchestrator{id: "orch-abcdef01", session: "sess", project: root, effort: info.ID, store: st}
	if err := st.InsertOrchestrator(store.Orchestrator{
		ID: o.id, SessionID: "sess", ProjectPath: root, Status: "running", EffortID: info.ID,
	}); err != nil {
		t.Fatal(err)
	}
	out, err := o.replyBuild()
	if err != nil || out != "building" {
		t.Fatalf("in place %q %v", out, err)
	}
	_, phase, err := st.OrchestratorState(o.id)
	if err != nil || phase != store.PhaseBuilding {
		t.Fatalf("phase %s %v", phase, err)
	}
	log, err := st.ChatLogEffort(root, info.ID, 10)
	if err != nil || !chatHas(log, InPlaceLine) {
		t.Fatalf("chat %v %+v", err, log)
	}
	if _, err := os.Stat(effort.WorktreePath(root, info.ID)); !os.IsNotExist(err) {
		t.Fatalf("worktree created: %v", err)
	}
	if err := o.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	tasks, err := loadTasksDir(effort.TasksDir(root, info.ID))
	if err != nil || len(tasks) != 1 || tasks[0].Goal != "Ship login" {
		t.Fatalf("tasks %v %+v", err, tasks)
	}
}

func TestBuildItKeepsTheGitError(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := gitRepo(t)
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	info, err := effort.Create(root, "Fix login")
	if err != nil {
		t.Fatal(err)
	}
	checkout := exec.Command("git", "checkout", "-b", effort.Branch(info.ID))
	checkout.Dir = root
	if out, err := checkout.CombinedOutput(); err != nil {
		t.Fatalf("checkout: %v %s", err, out)
	}
	if err := plan.WritePath(effort.PlanPath(root, info.ID), "# Plan\n\n## Goals\n- Ship login\n\n## Notes\n"); err != nil {
		t.Fatal(err)
	}
	st := openStore(t)
	o := &orchestrator{id: "orch-abcdef01", session: "sess", project: root, effort: info.ID, store: st}
	if err := st.InsertOrchestrator(store.Orchestrator{
		ID: o.id, SessionID: "sess", ProjectPath: root, Status: "running", EffortID: info.ID,
	}); err != nil {
		t.Fatal(err)
	}
	out, err := o.replyBuild()
	if err != nil {
		t.Fatal(err)
	}
	if out == "building" || strings.Contains(out, "invalid reference") || !strings.Contains(out, "git worktree add") {
		t.Fatalf("out %q", out)
	}
	_, phase, err := st.OrchestratorState(o.id)
	if err != nil || phase == store.PhaseBuilding {
		t.Fatalf("phase %s %v", phase, err)
	}
	tasks, err := loadTasksDir(effort.TasksDir(root, info.ID))
	if err != nil || len(tasks) != 0 {
		t.Fatalf("tasks %v %+v", err, tasks)
	}
}

func setParallel(root string, n int) error {
	body := []byte("default_traits:\n  - LocalDev\nagent:\n  max_turns: 40\n  parallel: " + strconv.Itoa(n) + "\n")
	return os.WriteFile(filepath.Join(root, ".ctrl84", "config.yaml"), body, 0o644)
}

func TestAdvanceBuildFinishesThePlan(t *testing.T) {
	root := t.TempDir()
	cfg := t.TempDir()
	if err := project.Init(root, cfg); err != nil {
		t.Fatal(err)
	}
	if err := plan.Write(root, "# Plan\n\n## Goals\n- Ship one\n\n## Notes\n"); err != nil {
		t.Fatal(err)
	}
	st := openStore(t)
	if err := st.InsertOrchestrator(store.Orchestrator{
		ID: "orch-abcdef01", SessionID: "sess", ProjectPath: root, Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPhase("orch-abcdef01", store.PhaseBuilding); err != nil {
		t.Fatal(err)
	}
	o := &orchestrator{id: "orch-abcdef01", session: "sess", project: root, store: st}
	if err := o.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	tasks, err := loadTasks(root)
	if err != nil || len(tasks) != 1 {
		t.Fatal(err)
	}
	if err := writeStatus(tasks, "Ship one", task.StatusDone, "done"); err != nil {
		t.Fatal(err)
	}
	if err := o.advanceBuild(); err != nil {
		t.Fatal(err)
	}
	_, phase, err := st.OrchestratorState(o.id)
	if err != nil || phase != store.PhaseBuilt {
		t.Fatalf("phase %s %v", phase, err)
	}
	log, err := st.ChatLog(root, 10)
	if err != nil || !chatHas(log, builtLine) {
		t.Fatalf("%v %+v", err, log)
	}
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func writeStatus(tasks []task.File, goal, status, summary string) error {
	for _, tf := range tasks {
		if tf.Goal != goal {
			continue
		}
		tf.Status = status
		tf.Summary = summary
		return tf.Write()
	}
	return errGoal(goal)
}

type errGoal string

func (e errGoal) Error() string { return "missing goal " + string(e) }

func countBody(chats []store.Chat, needle string) int {
	n := 0
	for _, c := range chats {
		if strings.Contains(c.Body, needle) {
			n++
		}
	}
	return n
}

func TestWantsBuildExactPhrases(t *testing.T) {
	yes := []string{"build", "Build it!", "start building", "start the build", "go ahead and build", "ship it."}
	for _, s := range yes {
		if !wantsBuild(s) {
			t.Fatalf("expected match for %q", s)
		}
	}
	no := []string{"don't build it yet", "please build it when ready", "start", "deploy", "implement", "lets go"}
	for _, s := range no {
		if wantsBuild(s) {
			t.Fatalf("unexpected match for %q", s)
		}
	}
}
