package agentpicker

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// commandWaitDelay is how long a cancelled command has to exit after SIGTERM
// before it is killed.
const commandWaitDelay = 2 * time.Second

type Command struct {
	Name   string
	Args   []string
	Input  io.Reader
	Env    map[string]string
	Stderr io.Writer
}

type Runner interface {
	LookPath(string) (string, error)
	Run(context.Context, Command) (string, error)
	ProcessArgs(int) ([]string, error)
	Terminate(int) error
}

type FileSystem interface {
	Glob(string) ([]string, error)
	ReadFile(string) ([]byte, error)
	Stat(string) (os.FileInfo, error)
	EvalSymlinks(string) (string, error)
}

type Clock interface {
	Now() time.Time
	// Sleep waits for d, or returns the context's error if it ends first.
	Sleep(context.Context, time.Duration) error
}

type OSRunner struct{}

func (OSRunner) LookPath(name string) (string, error) { return exec.LookPath(name) }

func (OSRunner) ProcessArgs(pid int) ([]string, error) { return processArgs(pid) }

func (OSRunner) Terminate(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Signal(syscall.SIGTERM)
}

func (OSRunner) Run(ctx context.Context, command Command) (string, error) {
	cmd := exec.CommandContext(ctx, command.Name, command.Args...)
	// On cancellation, let children such as fzf restore the terminal before
	// they are killed.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = commandWaitDelay
	var stdout bytes.Buffer
	cmd.Stdin = command.Input
	cmd.Stdout = &stdout
	cmd.Stderr = command.Stderr
	if len(command.Env) > 0 {
		env := make([]string, 0, len(os.Environ())+len(command.Env))
		for _, entry := range os.Environ() {
			key, _, _ := strings.Cut(entry, "=")
			if _, overridden := command.Env[key]; !overridden {
				env = append(env, entry)
			}
		}
		for key, value := range command.Env {
			env = append(env, key+"="+value)
		}
		cmd.Env = env
	}
	err := cmd.Run()
	return stdout.String(), err
}

type OSFileSystem struct{}

func (OSFileSystem) Glob(pattern string) ([]string, error) { return filepath.Glob(pattern) }
func (OSFileSystem) ReadFile(name string) ([]byte, error)  { return os.ReadFile(name) }
func (OSFileSystem) Stat(name string) (os.FileInfo, error) { return os.Stat(name) }
func (OSFileSystem) EvalSymlinks(name string) (string, error) {
	return filepath.EvalSymlinks(name)
}

type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now() }

func (RealClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type App struct {
	Runner     Runner
	FS         FileSystem
	Processes  processTable
	Clock      Clock
	Home       string
	Executable string
	Stdout     io.Writer
	Stderr     io.Writer
}

func NewApp() *App {
	home, _ := os.UserHomeDir()
	executable, _ := os.Executable()
	return &App{
		Runner:     OSRunner{},
		FS:         OSFileSystem{},
		Processes:  systemProcesses(OSRunner{}),
		Clock:      RealClock{},
		Home:       home,
		Executable: executable,
		Stdout:     os.Stdout,
		Stderr:     os.Stderr,
	}
}

func (a *App) run(ctx context.Context, name string, args ...string) (string, error) {
	return runCommand(ctx, a.Runner, Command{Name: name, Args: args})
}

// runCommand runs a command whose standard error is not shown to the user, and
// keeps that output in the error so that failures can be explained.
func runCommand(ctx context.Context, runner Runner, command Command) (string, error) {
	var stderr strings.Builder
	command.Stderr = &stderr
	out, err := runner.Run(ctx, command)
	if err != nil {
		return out, &commandError{detail: strings.TrimSpace(stderr.String()), err: err}
	}
	return out, nil
}

// commandError describes a failed command by what it wrote to standard error,
// or by its exit status if it wrote nothing. Callers add what was attempted.
type commandError struct {
	detail string
	err    error
}

func (e *commandError) Error() string {
	if e.detail != "" {
		return e.detail
	}
	return e.err.Error()
}

func (e *commandError) Unwrap() error { return e.err }

// exitCode returns the exit status of a command that ran and failed.
func exitCode(err error) (int, bool) {
	var exit interface{ ExitCode() int }
	if errors.As(err, &exit) {
		return exit.ExitCode(), true
	}
	return 0, false
}

func (a *App) tmux(ctx context.Context, args ...string) (string, error) {
	out, err := a.run(ctx, "tmux", args...)
	return trimLine(out), err
}
