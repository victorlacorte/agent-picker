package main

import (
	"bufio"
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

// Both binaries are built once per test run. The fake is built without the
// race detector even under go test -race: it is a fixture, and a
// race-instrumented process takes about a second to start on macOS.
var pickerBinary, fakeBinary string

func runTests(m *testing.M) int {
	dir, err := os.MkdirTemp("", "agent-picker-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	pickerBinary = filepath.Join(dir, "agent-picker")
	fakeBinary = filepath.Join(dir, "fake")
	for binary, pkg := range map[string]string{pickerBinary: ".", fakeBinary: "./internal/fake"} {
		if output, err := exec.Command("go", "build", "-o", binary, pkg).CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "build %s: %v\n%s", pkg, err, output)
			return 1
		}
	}
	return m.Run()
}

func TestPopupBlackBoxWithExplicitCommand(t *testing.T) {
	tmp := t.TempDir()
	binary := pickerBinary
	aliasTools(t, tmp, "tmux", "fzf", "codex")
	agent := startAgent(t, filepath.Join(tmp, "codex"))
	log := filepath.Join(tmp, "tmux.log")
	command := exec.Command(binary, "popup", "blackbox")
	command.Env = append(os.Environ(),
		"PATH="+tmp+string(os.PathListSeparator)+os.Getenv("PATH"),
		"AGENT_PICKER_TEST_LOG="+log,
		"AGENT_PICKER_TEST_PANES="+agent.tty+"\t%2\tcodex-two\tcodex-two:1.1\t/tmp/Codex Path\n",
	)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("run picker: %v\n%s", err, output)
	}
	contents, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	calls := string(contents)
	for _, want := range []string{
		"display-popup -c blackbox -w 77% -h 66% -E",
		"AGENT_PICKER_CLIENT='blackbox'",
		"select -provider 'all'",
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("missing %q in black-box calls:\n%s", want, calls)
		}
	}
}

func TestFailuresBlackBox(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		env      []string
		fzf      bool // put a fake fzf on PATH
		agent    bool // run a fake Codex agent in a pane
		code     int
		stderr   string
		messages string
	}{
		{name: "list", args: []string{"list"}, env: []string{"AGENT_PICKER_TEST_TMUX_FAIL=list-panes"},
			code: 1, stderr: "agent-picker: list tmux panes: fake tmux list-panes failed\n"},
		{name: "popup after select reported", args: []string{"popup", "blackbox"}, env: []string{"AGENT_PICKER_TEST_POPUP_STATUS=3"},
			fzf: true, agent: true},
		{name: "popup failed", args: []string{"popup", "blackbox"}, env: []string{"AGENT_PICKER_TEST_TMUX_FAIL=display-popup"},
			fzf: true, agent: true, messages: "display-message -c blackbox agent-picker: open popup: fake tmux display-popup failed\n"},
		{name: "popup failed without client", args: []string{"popup"}, env: []string{"AGENT_PICKER_TEST_TMUX_FAIL=display-popup"},
			fzf: true, agent: true, code: 1, stderr: "agent-picker: open popup: fake tmux display-popup failed\n"},
		{name: "popup without fzf", args: []string{"popup", "blackbox"}, agent: true,
			messages: "display-message -c blackbox agent-picker: fzf is required\n"},
		{name: "popup without fzf or client", args: []string{"popup"}, agent: true,
			code: 1, stderr: "agent-picker: fzf is required\n"},
		{name: "popup with no agents", args: []string{"popup", "blackbox"}, fzf: true,
			messages: "display-message -c blackbox agent-picker: no running agents found\n"},
		{name: "select in popup without fzf", args: []string{"select", "-buffer", "rows"}, env: []string{"AGENT_PICKER_CLIENT=blackbox"},
			code: 3, messages: "display-message -c blackbox agent-picker: fzf is required\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			aliasTools(t, tmp, "tmux", "codex")
			linkPS(t, tmp)
			if tt.fzf {
				aliasTools(t, tmp, "fzf")
			}
			_, terminal := openPTY(t)
			tty := terminal.Name()
			if tt.agent {
				tty = startAgent(t, filepath.Join(tmp, "codex")).tty
			}
			env := []string{
				// Only the fakes and ps are on PATH.
				"PATH=" + tmp, "AGENT_PICKER_TEST_LOG=" + filepath.Join(tmp, "tmux.log"),
				"AGENT_PICKER_TEST_PANES=" + tty + "\t%2\twork\twork:1.0\t/project\n",
			}
			log := filepath.Join(tmp, "tmux.log")
			command := exec.Command(pickerBinary, tt.args...)
			command.Env = append(os.Environ(), append(env, tt.env...)...)
			var stderr strings.Builder
			command.Stderr = &stderr
			err := command.Run()
			code := 0
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				code = exit.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			contents, _ := os.ReadFile(log)
			var messages strings.Builder
			for line := range strings.Lines(string(contents)) {
				if strings.HasPrefix(line, "display-message -c") {
					messages.WriteString(line)
				}
			}
			if code != tt.code || stderr.String() != tt.stderr || messages.String() != tt.messages {
				t.Fatalf("code=%d stderr=%q messages=%q", code, stderr.String(), messages.String())
			}
		})
	}
}

func TestListBlackBoxWithProviderAliases(t *testing.T) {
	tmp := t.TempDir()
	binary := pickerBinary
	aliasTools(t, tmp, "tmux", "fzf", "lsof", "jq", "codex", "claude")
	cursorVersion := filepath.Join(tmp, "share", "cursor-agent", "versions", "x")
	cursorBinary := filepath.Join(cursorVersion, "cursor-agent")
	if err := os.MkdirAll(cursorVersion, 0o755); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(fakeBinary)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cursorBinary, contents, 0o755); err != nil {
		t.Fatal(err)
	}
	cursorLauncher := filepath.Join(tmp, "cursor-agent")
	if err := os.Symlink(cursorBinary, cursorLauncher); err != nil {
		t.Fatal(err)
	}
	claude := startAgent(t, filepath.Join(tmp, "claude"))
	codex := startAgent(t, filepath.Join(tmp, "codex"))
	// Like the real one, it only shows the link it was started through.
	cursor := startAgent(t, cursorLauncher)
	claudePID, codexPID, cursorPID := claude.Process.Pid, codex.Process.Pid, cursor.Process.Pid

	claudeHome := filepath.Join(tmp, "claude home")
	codexHome := filepath.Join(tmp, "codex home")
	claudeRecord := filepath.Join(claudeHome, "sessions", "session.json")
	transcript := filepath.Join(claudeHome, "projects", "project", "session-id.jsonl")
	rollout := filepath.Join(codexHome, "sessions", "2026", "rollout-test.jsonl")
	chat := filepath.Join(tmp, ".cursor", "chats", "hash", "chat-id", "store.db-wal")
	for _, file := range []string{transcript, rollout, chat} {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(claudeRecord), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudeRecord, []byte(fmt.Sprintf(`{"pid":%d,"sessionId":"session-id","cwd":"/tmp/Claude Path","kind":"interactive"}`, claudePID)), 0o644); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(binary, "list", "--provider", "all")
	command.Env = append(os.Environ(),
		"PATH="+tmp+string(os.PathListSeparator)+os.Getenv("PATH"),
		"HOME="+tmp, "CLAUDE_CONFIG_DIR="+claudeHome, "CODEX_HOME="+codexHome,
		"CURSOR_CONFIG_DIR="+filepath.Join(tmp, ".cursor"),
		"AGENT_PICKER_TEST_PANES="+claude.tty+"\t%1\twork\twork:1.1\t/tmp/Claude Path\n"+
			codex.tty+"\t%2\tcodex-two\tcodex-two:1.1\t/tmp/Codex Path\n"+
			cursor.tty+"\t%3\tcursor-three\tcursor-three:1.1\t/tmp/Cursor Path\n",
		fmt.Sprintf("AGENT_PICKER_TEST_LSOF=p%d\nn%s\np%d\nn%s\n", codexPID, rollout, cursorPID, chat),
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("run list: %v\n%s", err, output)
	}
	rows := string(output)
	for _, want := range []string{
		fmt.Sprintf("%%1\t%d\tclaude\tunknown\t", claudePID), fmt.Sprintf("%%2\t%d\tcodex\tunknown\t", codexPID),
		fmt.Sprintf("%%3\t%d\tcursor\tunknown\t", cursorPID),
		"/tmp/Claude Path", "/tmp/Codex Path", "/tmp/Cursor Path",
	} {
		if !strings.Contains(rows, want) {
			t.Fatalf("missing %q in black-box rows:\n%s", want, rows)
		}
	}
}

type agent struct {
	*exec.Cmd
	tty string
}

// startAgent runs a fake agent in the foreground of its own terminal, as in a
// tmux pane. The picker finds it through the system's real process table.
func startAgent(t *testing.T, executable string) agent {
	t.Helper()
	master, terminal := openPTY(t)
	cmd := exec.Command(executable)
	cmd.Env = append(os.Environ(), "AGENT_PICKER_TEST_AGENT=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = terminal, terminal, terminal
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	// Linux shows no arguments for a process until the kernel has finished
	// setting it up, which can be after Start returns.
	if line, err := bufio.NewReader(master).ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("agent did not start: %q %v", line, err)
	}
	return agent{Cmd: cmd, tty: terminal.Name()}
}

// linkPS puts the system's ps in directory, for platforms that read processes
// with it.
func linkPS(t *testing.T, directory string) {
	t.Helper()
	ps, err := exec.LookPath("ps")
	if err != nil {
		return // Linux does not need it.
	}
	if err := os.Symlink(ps, filepath.Join(directory, "ps")); err != nil {
		t.Fatal(err)
	}
}

func TestTerminateBlackBoxRechecksIdentityAndSignalsFixture(t *testing.T) {
	tmp := t.TempDir()
	binary := pickerBinary
	aliasTools(t, tmp, "tmux", "lsof", "codex")
	agent := startAgent(t, filepath.Join(tmp, "codex"))
	env := append(os.Environ(), "PATH="+tmp+string(os.PathListSeparator)+os.Getenv("PATH"),
		"AGENT_PICKER_TEST_PANES="+agent.tty+"\t%2\twork\twork:1.0\t/project\n")
	list := exec.Command(binary, "rows", "-provider", "codex")
	list.Env = env
	output, err := list.CombinedOutput()
	if err != nil {
		t.Fatalf("list: %v\n%s", err, output)
	}
	fields := strings.Split(strings.TrimSuffix(string(output), "\n"), "\t")
	if len(fields) != 10 {
		t.Fatalf("unexpected row: %q", output)
	}
	args := []string{"terminate", "-provider", fields[2], "-pane", fields[0], "-pid", fields[1], "-identity", fields[3]}
	staleArgs := append(args[:len(args)-1:len(args)-1], strings.Repeat("a", 64))
	stale := exec.Command(binary, staleArgs...)
	stale.Env = env
	if output, err := stale.CombinedOutput(); err == nil || !strings.Contains(string(output), "agent changed") {
		t.Fatalf("stale identity: %v\n%s", err, output)
	}
	if err := agent.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("stale identity signalled fixture: %v", err)
	}
	// Reap the fixture as soon as it exits, as its shell would, since
	// terminate waits for it to be gone.
	done := make(chan error, 1)
	go func() { done <- agent.Wait() }()
	terminate := exec.Command(binary, args...)
	terminate.Env = env
	if output, err := terminate.CombinedOutput(); err != nil {
		t.Fatalf("terminate: %v\n%s", err, output)
	}
	select {
	case err := <-done:
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGTERM {
			t.Fatalf("fixture did not receive SIGTERM: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("fixture did not exit")
	}
}

func aliasTools(t *testing.T, directory string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.Symlink(fakeBinary, filepath.Join(directory, name)); err != nil {
			t.Fatal(err)
		}
	}
}

// version reports the module version that Go stamped into the binary.
func TestVersionBlackBox(t *testing.T) {
	info, err := buildinfo.ReadFile(pickerBinary)
	if err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(pickerBinary, "version").CombinedOutput()
	if want := "agent-picker " + info.Main.Version + "\n"; err != nil || string(output) != want {
		t.Fatalf("version: %v\n%q, want %q", err, output, want)
	}
}
