// Package task reads and writes ctrl84 task markdown files.
package task

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/thejarx/self-control-84/internal/paths"
	"gopkg.in/yaml.v3"
)

// Status values stored in a task file.
const (
	StatusPending    = "pending"
	StatusInProgress = "in_progress"
	StatusBlocked    = "blocked"
	StatusDone       = "done"
	StatusFailed     = "failed"
)

// Todo is one checklist item.
type Todo struct {
	Text string
	Done bool
}

// File is a task on disk.
type File struct {
	ID        string   `yaml:"id"`
	Title     string   `yaml:"title"`
	Status    string   `yaml:"status"`
	Agent     string   `yaml:"agent"`
	Created   string   `yaml:"created"`
	Traits    []string `yaml:"traits"`
	Effort    string   `yaml:"effort,omitempty"`
	ModelName string   `yaml:"model,omitempty"`
	ModelBase string   `yaml:"model_base_url,omitempty"`
	Goal      string   `yaml:"-"`
	Todos     []Todo   `yaml:"-"`
	Summary   string   `yaml:"-"`
	Path      string   `yaml:"-"`
}

var (
	todoLine = regexp.MustCompile(`^- \[([ xX])\] (.*)$`)
	taskName = regexp.MustCompile(`^TASK-(\d+)\.md$`)
)

// ValidStatus reports whether status is one the program writes.
func ValidStatus(status string) bool {
	switch status {
	case StatusPending, StatusInProgress, StatusBlocked, StatusDone, StatusFailed:
		return true
	default:
		return false
	}
}

// ModelSettableStatus reports whether a task agent may set this status with update_task.
func ModelSettableStatus(status string) bool {
	return status == StatusInProgress
}

// Create writes a new task under projectRoot/.ctrl84/tasks.
func Create(projectRoot, goal string, traits []string, agentID, modelName, modelBase string) (File, error) {
	return CreateIn(paths.TasksDir(projectRoot), "", goal, traits, agentID, modelName, modelBase)
}

// CreateIn writes a task into dir. effort is stored so the summary returns to that orchestrator.
func CreateIn(dir, effortID, goal string, traits []string, agentID, modelName, modelBase string) (File, error) {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return File{}, fmt.Errorf("goal is empty")
	}
	if agentID == "" {
		return File{}, fmt.Errorf("agent id is empty")
	}
	if len(traits) == 0 {
		return File{}, fmt.Errorf("traits are empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return File{}, err
	}
	id, err := nextID(dir)
	if err != nil {
		return File{}, err
	}
	f := File{
		ID:        id,
		Title:     titleFromGoal(goal),
		Status:    StatusPending,
		Agent:     agentID,
		Created:   time.Now().Format("2006-01-02"),
		Traits:    append([]string(nil), traits...),
		Effort:    effortID,
		ModelName: modelName,
		ModelBase: modelBase,
		Goal:      goal,
		Todos:     []Todo{{Text: checklistText(goal), Done: false}},
		Path:      filepath.Join(dir, id+".md"),
	}
	if err := f.Write(); err != nil {
		return File{}, err
	}
	return f, nil
}

// Load reads a task file.
func Load(path string) (File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return File{}, err
	}
	f, err := Parse(b)
	if err != nil {
		return File{}, fmt.Errorf("%s: %w", path, err)
	}
	f.Path = path
	return f, nil
}

// Parse decodes a task document.
func Parse(b []byte) (File, error) {
	text := string(b)
	if !strings.HasPrefix(text, "---\n") {
		return File{}, fmt.Errorf("missing frontmatter")
	}
	rest := text[len("---\n"):]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		return File{}, fmt.Errorf("frontmatter is not closed")
	}
	var f File
	if err := yaml.Unmarshal([]byte(rest[:end]), &f); err != nil {
		return File{}, fmt.Errorf("frontmatter: %w", err)
	}
	if f.ID == "" || f.Title == "" || f.Status == "" {
		return File{}, fmt.Errorf("frontmatter requires id, title, and status")
	}
	if !ValidStatus(f.Status) {
		return File{}, fmt.Errorf("unknown status %q", f.Status)
	}
	body := rest[end+len("\n---\n"):]
	f.Goal = strings.TrimSpace(section(body, "Goal"))
	f.Summary = strings.TrimSpace(section(body, "Summary"))
	for _, line := range strings.Split(section(body, "Progress"), "\n") {
		m := todoLine.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if m == nil {
			continue
		}
		f.Todos = append(f.Todos, Todo{Text: m[2], Done: m[1] != " "})
	}
	return f, nil
}

// LoadAll reads all task files from a directory.
func LoadAll(dir string) ([]File, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []File
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		tf, err := Load(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, tf)
	}
	return out, nil
}

// Write saves the task in canonical form.
func (f File) Write() error {
	if f.Path == "" {
		return fmt.Errorf("task path is empty")
	}
	if !ValidStatus(f.Status) {
		return fmt.Errorf("unknown status %q", f.Status)
	}
	var buf bytes.Buffer
	front, err := yaml.Marshal(struct {
		ID        string   `yaml:"id"`
		Title     string   `yaml:"title"`
		Status    string   `yaml:"status"`
		Agent     string   `yaml:"agent"`
		Created   string   `yaml:"created"`
		Traits    []string `yaml:"traits"`
		Effort    string   `yaml:"effort,omitempty"`
		ModelName string   `yaml:"model,omitempty"`
		ModelBase string   `yaml:"model_base_url,omitempty"`
	}{f.ID, f.Title, f.Status, f.Agent, f.Created, f.Traits, f.Effort, f.ModelName, f.ModelBase})
	if err != nil {
		return err
	}
	buf.WriteString("---\n")
	buf.Write(front)
	if !bytes.HasSuffix(front, []byte("\n")) {
		buf.WriteByte('\n')
	}
	buf.WriteString("---\n\n## Goal\n")
	buf.WriteString(strings.TrimSpace(f.Goal))
	buf.WriteString("\n\n## Progress\n")
	if len(f.Todos) == 0 {
		fmt.Fprintf(&buf, "- [ ] %s\n", checklistText(f.Goal))
	} else {
		for _, todo := range f.Todos {
			mark := " "
			if todo.Done {
				mark = "x"
			}
			fmt.Fprintf(&buf, "- [%s] %s\n", mark, todo.Text)
		}
	}
	buf.WriteString("\n## Summary\n")
	if s := strings.TrimSpace(f.Summary); s != "" {
		buf.WriteString(s)
		buf.WriteByte('\n')
	}
	return os.WriteFile(f.Path, buf.Bytes(), 0o644)
}

// SetProgress replaces the checklist and status, then writes the file.
func (f *File) SetProgress(status string, todos []Todo) error {
	if !ValidStatus(status) {
		return fmt.Errorf("unknown status %q", status)
	}
	f.Status = status
	if todos != nil {
		f.Todos = todos
	}
	return f.Write()
}

func section(body, name string) string {
	header := "## " + name
	idx := strings.Index(body, header)
	if idx < 0 {
		return ""
	}
	rest := body[idx+len(header):]
	rest = strings.TrimPrefix(rest, "\n")
	if next := strings.Index(rest, "\n## "); next >= 0 {
		rest = rest[:next]
	}
	return rest
}

func nextID(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	max := 0
	for _, e := range entries {
		m := taskName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		if n > max {
			max = n
		}
	}
	n := max + 1
	if n < 1000 {
		return fmt.Sprintf("TASK-%03d", n), nil
	}
	return fmt.Sprintf("TASK-%d", n), nil
}

func checklistText(goal string) string {
	line := strings.TrimSpace(goal)
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	if line == "" {
		return "Complete the goal"
	}
	return line
}

func titleFromGoal(goal string) string {
	line := goal
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return "task"
	}
	if utf8.RuneCountInString(line) <= 80 {
		return line
	}
	r := []rune(line)
	return string(r[:80])
}
