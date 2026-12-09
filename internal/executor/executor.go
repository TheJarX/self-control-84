// Package executor is the only path that runs a process for an agent.
package executor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/thejarx/self-control-84/internal/permissions"
	"github.com/thejarx/self-control-84/internal/redact"
)

const maxCapture = 1 << 20

// Result is a permission decision plus output when the command ran.
type Result struct {
	Ran          bool
	NeedApproval bool
	Destructive  bool
	RuleKey      string
	RuleID       string
	Display      string
	Stdout       string
	Stderr       string
	Exit         int
}

// Executor checks permissions and then runs an argv array. It never starts a shell.
type Executor struct {
	Engine *permissions.Engine
	Redact *redact.Redactor
}

// Run evaluates argv and executes it only when the decision is allow.
func (e *Executor) Run(ctx context.Context, project string, traits, grants []string, argv []string) (Result, error) {
	d, err := e.Engine.Evaluate(permissions.Input{
		Project: project,
		Traits:  traits,
		Grants:  grants,
		Op:      "command",
		Argv:    argv,
	})
	if err != nil {
		return Result{}, err
	}
	res := Result{
		Destructive: d.Destructive,
		RuleKey:     d.RuleKey,
		RuleID:      d.RuleID,
		Display:     e.Redact.Scrub(d.Display),
	}
	if d.Effect != permissions.Allow {
		res.NeedApproval = true
		return res, nil
	}
	stdout, stderr, code, err := e.Execute(ctx, project, argv)
	if err != nil {
		return Result{}, err
	}
	res.Ran = true
	res.Stdout = stdout
	res.Stderr = stderr
	res.Exit = code
	return res, nil
}

// Execute runs an already approved command and redacts its output.
// It kills the entire process group on timeout or cancellation to prevent
// background processes from holding stdout/stderr pipes open indefinitely.
func (e *Executor) Execute(ctx context.Context, project string, argv []string) (string, string, int, error) {
	if len(argv) == 0 {
		return "", "", 0, fmt.Errorf("command argv is empty")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = project
	// name-only strip; a secret under an ordinary name still leaks. Isolation replaces this.
	cmd.Env = scrubbedEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdout, stderr capBuffer
	stdout.max = maxCapture
	stderr.max = maxCapture
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", "", 0, err
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()
	select {
	case <-ctx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		return "", "", 0, ctx.Err()
	case err := <-done:
		exit := 0
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				exit = ee.ExitCode()
				err = nil
			} else if ctx.Err() != nil {
				return "", "", 0, ctx.Err()
			} else {
				return "", "", 0, err
			}
		}
		// Kill any remaining processes in the group after the main command
		// exits. This handles shell commands that background a job and then
		// exit, leaving the background job with inherited pipes.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		return e.finish(&stdout), e.finish(&stderr), exit, nil
	}
}

func (e *Executor) finish(b *capBuffer) string {
	s := b.String()
	if b.n > b.max {
		s += "\n[truncated]"
	}
	return e.Redact.Scrub(s)
}

func scrubbedEnv(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, entry := range environ {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || redact.SecretEnvName(key) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

type capBuffer struct {
	buf bytes.Buffer
	n   int
	max int
}

func (b *capBuffer) Write(p []byte) (int, error) {
	if b.n < b.max {
		take := b.max - b.n
		if take > len(p) {
			take = len(p)
		}
		_, _ = b.buf.Write(p[:take])
	}
	b.n += len(p)
	return len(p), nil
}

func (b *capBuffer) String() string { return b.buf.String() }
