package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/thejarx/self-control-84/internal/agent"
	"github.com/thejarx/self-control-84/internal/paths"
	"github.com/thejarx/self-control-84/internal/project"
	"github.com/thejarx/self-control-84/internal/redact"
	"github.com/thejarx/self-control-84/internal/store"
	"github.com/thejarx/self-control-84/internal/tui"
)

const usage = `ctrl84 is a terminal dashboard for task agents.

Usage:
  ctrl84 [--config-dir DIR]
  ctrl84 init [--config-dir DIR] [path]
  ctrl84 agent --task FILE --session ID --db FILE [--config-dir DIR]
  ctrl84 orchestrator --project PATH --session ID --db FILE [--config-dir DIR] [--id ID] [--effort ID]

The dashboard lists registered projects. Open one to see its plan, agents,
and orchestrator. Agents run as child processes and stop when you quit.
Commands run as argv arrays, with no shell.

Global config and the runtime database live in ~/.config/ctrl84/.
A project is a directory that contains .ctrl84/.
Set CTRL84_API_KEY to override model.api_key. The key is not logged.
`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		return runTUI(nil)
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(os.Stdout, usage)
		return 0
	case "init":
		return runInit(args[1:])
	case "agent":
		return runAgent(args[1:])
	case "orchestrator":
		return runOrchestrator(args[1:])
	default:
		if len(args[0]) > 0 && args[0][0] == '-' {
			return runTUI(args)
		}
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

func runInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configDir := fs.String("config-dir", "", "config directory (default ~/.config/ctrl84)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dir, err := chooseConfig(*configDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	path := "."
	if fs.NArg() > 0 {
		path = fs.Arg(0)
	}
	if err := project.Init(path, dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	abs, err := project.FindRoot(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("initialized %s\n", abs)
	return 0
}

func runAgent(args []string) int {
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	taskPath := fs.String("task", "", "task file")
	session := fs.String("session", "", "dashboard session id")
	dbPath := fs.String("db", "", "sqlite database")
	configDir := fs.String("config-dir", "", "config directory")
	workRoot := fs.String("work-root", "", "directory for file and command tools")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *taskPath == "" || *session == "" || *dbPath == "" {
		fmt.Fprintln(os.Stderr, "agent requires --task, --session, and --db")
		return 2
	}
	dir, err := chooseConfig(*configDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := agent.Run(ctx, agent.Options{
		TaskPath: *taskPath, SessionID: *session, DBPath: *dbPath, ConfigDir: dir, WorkRoot: *workRoot,
	}); err != nil {
		printError(err)
		return 1
	}
	return 0
}

func runOrchestrator(args []string) int {
	fs := flag.NewFlagSet("orchestrator", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	projectPath := fs.String("project", "", "project root")
	session := fs.String("session", "", "dashboard session id")
	dbPath := fs.String("db", "", "sqlite database")
	configDir := fs.String("config-dir", "", "config directory")
	id := fs.String("id", "", "orchestrator id")
	effortID := fs.String("effort", "", "effort id")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *projectPath == "" || *session == "" || *dbPath == "" {
		fmt.Fprintln(os.Stderr, "orchestrator requires --project, --session, and --db")
		return 2
	}
	dir, err := chooseConfig(*configDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := agent.RunOrchestrator(ctx, agent.OrchestratorOptions{
		Project: *projectPath, SessionID: *session, DBPath: *dbPath, ConfigDir: dir, ID: *id, Effort: *effortID,
	}); err != nil && ctx.Err() == nil {
		printError(err)
		return 1
	}
	return 0
}

func runTUI(args []string) int {
	fs := flag.NewFlagSet("ctrl84", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configDir := fs.String("config-dir", "", "config directory (default ~/.config/ctrl84)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dir, err := chooseConfig(*configDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if _, err := project.EnsureConfigDir(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	cfg, err := project.LoadGlobal(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	db, err := store.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer db.Close()
	session, err := newSession()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	m := tui.New(tui.Config{ConfigDir: dir, SessionID: session, DB: db, Global: cfg, CWD: cwd})
	p := tea.NewProgram(m)
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func chooseConfig(flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	return paths.DefaultConfigDir()
}

func printError(err error) {
	fmt.Fprintln(os.Stderr, redact.FromProcess().Scrub(err.Error()))
}

func newSession() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
