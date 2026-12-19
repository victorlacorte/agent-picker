package agentpicker

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// startCancelledCommand runs script with OSRunner, cancels it once the script
// has created its ready file, and returns how long Run took to return after
// the cancel, and its error.
func startCancelledCommand(t *testing.T, script string) (time.Duration, error) {
	t.Helper()
	ready := filepath.Join(t.TempDir(), "ready")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := OSRunner{}.Run(ctx, Command{Name: "sh", Args: []string{"-c", script, "sh", ready}})
		done <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("command did not start")
		}
	}
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		return time.Since(start), err
	case <-time.After(commandWaitDelay + 5*time.Second):
		t.Fatal("command was not stopped")
		return 0, nil
	}
}

func TestOSRunnerCancelSendsSIGTERM(t *testing.T) {
	_, err := startCancelledCommand(t, `trap 'exit 7' TERM; : > "$1"; while :; do sleep 0.05; done`)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("want exit status 7 from the TERM trap, got %v", err)
	}
}

func TestOSRunnerCancelKillsAfterWaitDelay(t *testing.T) {
	elapsed, err := startCancelledCommand(t, `trap '' TERM; : > "$1"; exec sleep 60`)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("want SIGKILL after the wait delay, got %v", err)
	}
	if elapsed < commandWaitDelay {
		t.Fatalf("killed after %v, before the %v wait delay", elapsed, commandWaitDelay)
	}
}
