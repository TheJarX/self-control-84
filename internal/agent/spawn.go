package agent

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/thejarx/self-control-84/internal/project"
	"github.com/thejarx/self-control-84/internal/task"
)

// NewID returns an agent id with 8 hex characters.
func NewID() (string, error) {
	return newPrefixedID("agent-")
}

// NewOrchestratorID returns an orchestrator id with 8 hex characters.
func NewOrchestratorID() (string, error) {
	return newPrefixedID("orch-")
}

func newPrefixedID(prefix string) (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b[:]), nil
}

// Start launches this executable as `ctrl84 agent` in its own process group.
func Start(opt Options) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	args := []string{"agent",
		"--task", opt.TaskPath,
		"--session", opt.SessionID,
		"--db", opt.DBPath,
		"--config-dir", opt.ConfigDir,
	}
	if opt.WorkRoot != "" {
		args = append(args, "--work-root", opt.WorkRoot)
	}
	cmd := exec.Command(exe, args...)
	root, err := project.FindRoot(filepath.Dir(opt.TaskPath))
	if err != nil {
		return nil, err
	}
	cmd.Dir = root
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	cmd.Stdin = devnull
	logDir := filepath.Join(opt.ConfigDir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		devnull.Close()
		return nil, err
	}
	tfName := filepath.Base(opt.TaskPath)
	agentID := taskAgentID(opt.TaskPath)
	logName := tfName
	if agentID != "" {
		logName = tfName + "-" + agentID
	}
	logFile, err := os.Create(filepath.Join(logDir, logName+".log"))
	if err != nil {
		devnull.Close()
		return nil, err
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		logFile.Close()
		devnull.Close()
		return nil, err
	}
	logFile.Close()
	devnull.Close()
	return cmd, nil
}

// StartOrchestrator launches `ctrl84 orchestrator` for one project.
func StartOrchestrator(projectRoot, session, dbPath, configDir, id, effortID string) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	args := []string{"orchestrator",
		"--project", projectRoot,
		"--session", session,
		"--db", dbPath,
		"--config-dir", configDir,
		"--id", id,
	}
	if effortID != "" {
		args = append(args, "--effort", effortID)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = projectRoot
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	cmd.Stdin = devnull
	logDir := filepath.Join(configDir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		devnull.Close()
		return nil, err
	}
	logFile, err := os.Create(filepath.Join(logDir, "orchestrator-"+id+".log"))
	if err != nil {
		devnull.Close()
		return nil, err
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		logFile.Close()
		devnull.Close()
		return nil, err
	}
	logFile.Close()
	devnull.Close()
	return cmd, nil
}

// taskAgentID returns the agent id stored in a task file, or an empty string.
func taskAgentID(path string) string {
	tf, err := task.Load(path)
	if err != nil {
		return ""
	}
	return tf.Agent
}
