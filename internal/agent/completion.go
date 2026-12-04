package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/thejarx/self-control-84/internal/effort"
	"github.com/thejarx/self-control-84/internal/model"
	"github.com/thejarx/self-control-84/internal/plan"
	"github.com/thejarx/self-control-84/internal/redact"
	"github.com/thejarx/self-control-84/internal/store"
	"github.com/thejarx/self-control-84/internal/task"
)

const completionFile = "completion.md"

func (o *orchestrator) generateCompletion() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return GenerateCompletion(ctx, o.store, o.project, o.effort, o.id, o.client, o.red)
}

// ContinueEffort resets a built effort back to planning so the user can
// request further changes without losing the existing plan or tasks.
func ContinueEffort(db *store.Store, orchID string) error {
	return db.SetPhase(orchID, store.PhasePlanning)
}

// GenerateCompletion builds a deterministic completion report from plan
// and task data, then tries to enhance it with the orchestrator model.
// The report is written to .ctrl84/efforts/<id>/completion.md.
// On model failure the deterministic version is kept.
func GenerateCompletion(ctx context.Context, st *store.Store, root, effortID, orchID string, client *model.Client, red *redact.Redactor) error {
	dir := effort.Dir(root, effortID)
	compPath := filepath.Join(dir, completionFile)

	doc, err := plan.LoadPath(effort.PlanPath(root, effortID))
	if err != nil {
		doc = plan.Doc{Body: "(plan unavailable)"}
	}
	tasks, err := loadTasksDir(effort.TasksDir(root, effortID))
	if err != nil {
		tasks = nil
	}

	det := deterministicReport(doc, tasks)
	best := det

	if client != nil {
		prompt := completionPrompt(doc, tasks)
		msg, err := client.Complete(ctx, []model.Message{
			{Role: "system", Content: "You are a technical writer. Generate a completion report based on the plan and task data provided. Do not invent details."},
			{Role: "user", Content: prompt},
		}, nil)
		if err == nil && msg.Content != "" {
			scrubbed := red.Scrub(msg.Content)
			if len(scrubbed) > 50 {
				best = "# What has been done\n\n" + scrubbed + "\n\n---\n\n" + det
			}
		}
	}

	_ = os.MkdirAll(dir, 0o755)
	return os.WriteFile(compPath, []byte(best), 0o644)
}

func deterministicReport(doc plan.Doc, tasks []task.File) string {
	var b strings.Builder
	b.WriteString("## Goals\n\n")
	for _, g := range doc.Goals {
		mark := " "
		for _, tf := range tasks {
			if tf.Goal == g && tf.Status == task.StatusDone {
				mark = "x"
				break
			}
		}
		b.WriteString(fmt.Sprintf("- [%s] %s\n", mark, g))
	}
	b.WriteString("\n## Evidence\n\n")
	for _, tf := range tasks {
		b.WriteString(fmt.Sprintf("- **%s** (%s): %s\n", tf.ID, tf.Status, tf.Summary))
	}
	return b.String()
}

func completionPrompt(doc plan.Doc, tasks []task.File) string {
	var b strings.Builder
	b.WriteString("Plan:\n")
	b.WriteString(doc.Body)
	b.WriteString("\n\nTasks:\n")
	for _, tf := range tasks {
		b.WriteString(fmt.Sprintf("- %s (%s): %s\n", tf.ID, tf.Status, tf.Summary))
	}
	b.WriteString("\n\nGenerate a brief completion report covering:\n")
	b.WriteString("- What has been done (user-visible outcomes)\n")
	b.WriteString("- Why (intent and key tradeoffs, if recorded)\n")
	b.WriteString("- How (approach, important files, verification)\n")
	b.WriteString("Do not invent details. If something was not recorded, say so.\n")
	return b.String()
}

// ForkEffort creates a new effort derived from an existing one.
// It copies the completion report as context and branches from the parent's
// worktree when one exists.
func ForkEffort(root, parentID, newName string) (string, error) {
	info, err := effort.Create(root, newName)
	if err != nil {
		return "", err
	}
	newDir := effort.Dir(root, info.ID)

	_ = os.WriteFile(filepath.Join(newDir, "parent"), []byte(parentID+"\n"), 0o644)

	src := filepath.Join(effort.Dir(root, parentID), completionFile)
	if b, err := os.ReadFile(src); err == nil {
		ctxPath := filepath.Join(newDir, "context.md")
		_ = os.WriteFile(ctxPath, b, 0o644)
	}

	parentBranch := effort.Branch(parentID)
	if gitLocalBranch(root, parentBranch) {
		dest := effort.WorktreePath(root, info.ID)
		_ = os.MkdirAll(filepath.Dir(dest), 0o755)
		newBranch := effort.Branch(info.ID)
		cmd := exec.Command("git", "worktree", "add", "-b", newBranch, dest, parentBranch)
		cmd.Dir = root
		_ = cmd.Run()
	}

	return info.ID, nil
}
