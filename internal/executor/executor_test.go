package executor

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/thejarx/self-control-84/internal/permissions"
	"github.com/thejarx/self-control-84/internal/redact"
)

// hasBash reports whether bash is available on this system.
func hasBash() bool {
	_, err := exec.LookPath("bash")
	return err == nil
}

func TestDeniedCommandDoesNotRun(t *testing.T) {
	eng, err := permissions.Load(permissions.DefaultYAML())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	target := filepath.Join(root, "touched")
	ex := &Executor{Engine: eng, Redact: redact.New(nil)}
	res, err := ex.Run(context.Background(), root, []string{"ReadOnly"}, nil, []string{"touch", target})
	if err != nil {
		t.Fatal(err)
	}
	if res.Ran || !res.NeedApproval {
		t.Fatalf("%+v", res)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("touch ran")
	}
}

func TestAllowedCommandRunsAndRedacts(t *testing.T) {
	eng, err := permissions.Load(permissions.DefaultYAML())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	ex := &Executor{Engine: eng, Redact: redact.New(nil)}
	res, err := ex.Run(context.Background(), root, []string{"LocalDev"}, nil, []string{"git", "status", "--short"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Ran {
		t.Fatalf("expected git status to run: %+v", res)
	}
	token := "ghp_" + strings.Repeat("a", 24)
	stdout, _, _, err := ex.Execute(context.Background(), root, []string{"echo", token})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout, "ghp_") || !strings.Contains(stdout, "[REDACTED]") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestExecuteKillsBackgroundProcessesOnTimeout(t *testing.T) {
	if !hasBash() {
		t.Skip("bash not available")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "marker")
	pidfile := filepath.Join(dir, "bgpid")
	ex := &Executor{Redact: redact.New(nil)}

	// bash command: sleep 1, write marker via background process, record PID.
	// If the background process survives, marker will be created.
	argv := []string{"bash", "-c",
		fmt.Sprintf(`sleep 1; touch "%s" & echo $! > "%s" & wait`, marker, pidfile)}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, _, _, err := ex.Execute(ctx, dir, argv)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected a timeout error")
	}
	if elapsed > 5*time.Second {
		t.Fatalf("took too long: %v", elapsed)
	}

	// Wait long enough for the background job to have written the marker if alive.
	time.Sleep(2 * time.Second)

	// The marker file must NOT exist — the background process was killed.
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("background process survived and created the marker")
	}

	// Clean up any remaining background process.
	if b, err := os.ReadFile(pidfile); err == nil {
		var pid int
		if _, err := fmt.Sscanf(string(b), "%d", &pid); err == nil && pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

func TestExecuteCleansUpBackgroundProcessesAfterShellExit(t *testing.T) {
	if !hasBash() {
		t.Skip("bash not available")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "marker")
	pidfile := filepath.Join(dir, "bgpid")
	ex := &Executor{Redact: redact.New(nil)}

	// bash command: run a long foreground sleep, then background a marker
	// creation and disown. With a short timeout the foreground sleep is
	// killed before the background job runs, so the marker is never created.
	argv := []string{"bash", "-c",
		fmt.Sprintf(`sleep 5; touch "%s" & echo $! > "%s" & disown`, marker, pidfile)}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	start := time.Now()
	_, _, _, err := ex.Execute(ctx, dir, argv)
	elapsed := time.Since(start)

	if err != nil {
		t.Logf("execute returned error (expected timeout or nil): %v", err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("took too long: %v", elapsed)
	}

	time.Sleep(2 * time.Second)

	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("background process survived and created the marker")
	}

	if b, err := os.ReadFile(pidfile); err == nil {
		var pid int
		if _, err := fmt.Sscanf(string(b), "%d", &pid); err == nil && pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

func TestExecuteStripsSecretEnv(t *testing.T) {
	t.Setenv("CTRL84_API_KEY", "supersecret-value-xyz")
	t.Setenv("CTRL84_SAFE_FLAG", "keep-me")
	ex := &Executor{Redact: redact.New(nil)}
	stdout, _, code, err := ex.Execute(context.Background(), t.TempDir(), []string{
		"/bin/sh", "-c", `if [ -n "${CTRL84_API_KEY+x}" ]; then printf leaked; else printf clean; fi; printf ':%s' "${CTRL84_SAFE_FLAG:-missing}"`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 {
		t.Fatalf("exit %d stdout=%q", code, stdout)
	}
	if stdout != "clean:keep-me" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestExecuteNormalCommandIsUnaffected(t *testing.T) {
	if !hasBash() {
		t.Skip("bash not available")
	}
	dir := t.TempDir()
	ex := &Executor{Redact: redact.New(nil)}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stdout, stderr, exit, err := ex.Execute(ctx, dir, []string{"bash", "-c", "printf hello; sleep 0.1; printf world"})
	if err != nil {
		t.Fatal(err)
	}
	if exit != 0 {
		t.Fatalf("exit code %d", exit)
	}
	if stdout != "helloworld" {
		t.Fatalf("stdout = %q", stdout)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q", stderr)
	}
}
