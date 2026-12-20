package agentpicker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeRunner struct {
	mu        sync.Mutex
	available map[string]bool
	paths     map[string]string
	argv      map[int][]string
	argErrors map[int]error
	handle    func(Command) (string, error)
	handleCtx func(context.Context, Command) (string, error)
	// fzfVersion answers fzf --version, which no handler sees.
	fzfVersion string
	commands   []Command
	lookups    []string
}

func (r *fakeRunner) LookPath(name string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lookups = append(r.lookups, name)
	if path, ok := r.paths[name]; ok {
		return path, nil
	}
	if r.available[name] {
		if name == "cursor-agent" {
			return "/fake/share/cursor-agent/versions/x/cursor-agent", nil
		}
		return "/fake/" + filepath.Base(name), nil
	}
	return "", errors.New("not found")
}

func (r *fakeRunner) Run(ctx context.Context, command Command) (string, error) {
	r.mu.Lock()
	r.commands = append(r.commands, command)
	handle, handleCtx := r.handle, r.handleCtx
	r.mu.Unlock()
	if command.Name == "fzf" && reflect.DeepEqual(command.Args, []string{"--version"}) {
		return r.fzfVersion, nil
	}
	if handleCtx != nil {
		out, err := handleCtx(ctx, command)
		if command.Name == "ps" {
			out = processFixture(out)
		}
		return out, err
	}
	if handle != nil {
		out, err := handle(command)
		if command.Name == "ps" {
			out = processFixture(out)
		}
		return out, err
	}
	return "", nil
}

func (r *fakeRunner) Commands() []Command {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Command(nil), r.commands...)
}

func (r *fakeRunner) Lookups() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.lookups...)
}

type fakeClock struct {
	now time.Time
}

func (r *fakeRunner) ProcessArgs(pid int) ([]string, error) {
	if err := r.argErrors[pid]; err != nil {
		return nil, err
	}
	if args, ok := r.argv[pid]; ok {
		return args, nil
	}
	return []string{"agent"}, nil
}

func (r *fakeRunner) Terminate(pid int) error {
	_, err := r.Run(context.Background(), Command{Name: "kill", Args: []string{"-TERM", strconv.Itoa(pid)}})
	return err
}

// Existing discovery fixtures use pid/ppid/tty/command for readability. Supply
// stable starts and job-control metadata; independent roots on the same tty are
// background jobs, while descendants inherit their root's process group.
func processFixture(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	byPID := make(map[string][]string)
	foreground := make(map[string]string)
	for _, line := range lines {
		f := strings.Fields(line)
		if len(f) < 4 || len(f) >= 12 {
			return out
		}
		byPID[f[0]] = f
		if foreground[f[2]] == "" {
			foreground[f[2]] = f[0]
		}
	}
	var rows []string
	for _, line := range lines {
		f := strings.Fields(line)
		root := f
		for range lines {
			parent, ok := byPID[root[1]]
			if !ok || parent[2] != f[2] {
				break
			}
			root = parent
		}
		rows = append(rows, fmt.Sprintf("%s %s %s %s %s S Mon Jan 2 12:00:00 2006 %s", f[0], f[1], root[0], foreground[f[2]], f[2], strings.Join(f[3:], " ")))
	}
	return strings.Join(rows, "\n") + "\n"
}

func (c *fakeClock) Now() time.Time { return c.now }

// Sleep advances the clock at once.
func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.now = c.now.Add(d)
	return nil
}

func newTestApp(runner *fakeRunner, clock *fakeClock, home string) *App {
	return &App{Runner: runner, FS: OSFileSystem{}, Processes: psProcesses{runner: runner}, Clock: clock, Home: home, Executable: "/bin/agent picker"}
}

// installCursor mirrors a real Cursor CLI installation, where the launcher on
// PATH is a link into a versioned directory.
func installCursor(t *testing.T, home, launcherName string) (launcher, install string) {
	t.Helper()
	install = filepath.Join(home, ".local", "share", "cursor-agent", "versions", "x")
	launcher = filepath.Join(home, ".local", "bin", launcherName)
	if err := os.MkdirAll(install, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(install, "cursor-agent")
	if err := os.WriteFile(binary, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(binary, launcher); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(install)
	if err != nil {
		t.Fatal(err)
	}
	return launcher, resolved
}

func fakeAgentResponse(command Command) (string, bool) {
	joined := strings.Join(command.Args, " ")
	switch {
	case command.Name == "ps" && joined == "-Ao pid=,ppid=,pgid=,tpgid=,tty=,stat=,lstart=,comm=":
		return "100 1 ttys001 claude\n200 1 ttys002 codex\n" +
			"300 1 ttys003 /fake/share/cursor-agent/versions/x/node\n", true
	case command.Name == "tmux" && strings.HasPrefix(joined, "list-panes -a"):
		return "/dev/ttys001\t%8\twork\twork:1.1\t/tmp/claude\n" +
			"/dev/ttys002\t%9\tcodex-project\tcodex-project:1.1\t/tmp/codex\n" +
			"/dev/ttys003\t%10\tcursor-project\tcursor-project:1.1\t/tmp/cursor\n", true
	default:
		return "", false
	}
}

func TestProvidersAndAggregation(t *testing.T) {
	home := t.TempDir()
	claudeHome := filepath.Join(home, "Claude Home")
	codexHome := filepath.Join(home, "Codex Home")
	t.Setenv("CLAUDE_CONFIG_DIR", claudeHome)
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv("CURSOR_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	waitFile := filepath.Join(claudeHome, "projects", "one", "wait-id.jsonl")
	claudeRecords := map[string]string{
		"wait.json":   `{"pid":100,"sessionId":"wait-id","cwd":"/tmp/Path With Spaces","kind":"interactive","status":"waiting"}`,
		"busy.json":   `{"pid":101,"sessionId":"busy-id","cwd":"` + home + `","kind":"interactive","status":"busy","statusUpdatedAt":1783943700000}`,
		"hidden.json": `{"pid":999,"sessionId":"hidden","cwd":"/tmp","kind":"interactive"}`,
		"worker.json": `{"pid":998,"sessionId":"worker","cwd":"/tmp","kind":"background"}`,
	}
	oldRollout := filepath.Join(codexHome, "sessions", "2026", "rollout-old.jsonl")
	newRollout := filepath.Join(codexHome, "sessions", "2026", "rollout-new.jsonl")
	chatStore := filepath.Join(home, ".cursor", "chats", "project hash", "chat-id", "store.db")
	chatWAL := filepath.Join(home, ".cursor", "chats", "project hash", "chat-id", "store.db-wal")
	cursorLauncher, cursorInstall := installCursor(t, home, "agent")
	for _, file := range []string{waitFile, oldRollout, newRollout, chatStore, chatWAL} {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, contents := range claudeRecords {
		file := filepath.Join(claudeHome, "sessions", name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	waitTime, oldTime, newTime := now.Add(-time.Minute), now.Add(-3*time.Minute), now.Add(-2*time.Minute)
	staleChat, freshChat := now.Add(-9*time.Minute), now.Add(-4*time.Minute)
	for file, stamp := range map[string]time.Time{
		waitFile: waitTime, oldRollout: oldTime, newRollout: newTime,
		chatStore: staleChat, chatWAL: freshChat,
	} {
		if err := os.Chtimes(file, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	runner := &fakeRunner{
		available: map[string]bool{"codex": true, "cursor-agent": true, "lsof": true},
		paths:     map[string]string{"cursor-agent": cursorLauncher},
	}
	runner.handle = func(command Command) (string, error) {
		joined := command.Name + " " + strings.Join(command.Args, " ")
		switch {
		case joined == "ps -Ao pid=,ppid=,pgid=,tpgid=,tty=,stat=,lstart=,comm=":
			return "100 1 ttys001 claude\n101 1 ttys002 claude\n" +
				"200 1 ttys003 /mock/codex\n201 200 ttys003 codex\n206 1 ttys003 codex\n202 1 ttys004 codex\n203 1 ttys004 codex-helper\n" +
				"300 1 ttys005 " + cursorLauncher + "\n" +
				"301 300 ttys005 " + cursorInstall + "/node\n" +
				"302 301 ttys005 " + cursorInstall + "/node\n", nil
		case strings.HasPrefix(joined, "tmux list-panes"):
			return "/dev/ttys001\t%1\twork\twork:1.1\t/tmp/ignored\n" +
				"/dev/ttys002\t%2\tclaude-two\tclaude-two:1.1\t/tmp/ignored\n" +
				"/dev/ttys003\t%3\tcodex-three\tcodex-three:1.1\t" + home + "/Project With Spaces\n" +
				"/dev/ttys004\t%4\twork\twork:2.1\t/tmp/loose path\n" +
				"/dev/ttys005\t%5\tcursor-five\tcursor-five:1.1\t/tmp/cursor path\n", nil
		case joined == "lsof -a -p 200,201,202 -Fn":
			return "p200\nn" + oldRollout + "\np201\nn" + newRollout + "\np202\n", nil
		case joined == "lsof -a -p 300,301,302 -Fn":
			return "p300\nn" + chatStore + "\np301\nn" + chatWAL + "\np302\nn" + filepath.Join(home, ".cursor", "chats", "unopened.log") + "\n", nil
		case strings.HasPrefix(joined, "lsof "):
			return "", nil
		case strings.HasPrefix(joined, "tmux show-option"):
			return "", nil
		default:
			return "", fmt.Errorf("unexpected command: %s", joined)
		}
	}
	app := newTestApp(runner, &fakeClock{now: now}, home)
	agents := mustAgents(t, app, "all")
	commands := runner.Commands()
	if got := countCommand(commands, "ps", "-Ao pid=,ppid=,pgid=,tpgid=,tty=,stat=,lstart=,comm="); got != 1 {
		t.Fatalf("process inventory ran %d times, want 1:\n%s", got, commandLines(commands))
	}
	if got := countCommandPrefix(commands, "tmux", "list-panes -a"); got != 1 {
		t.Fatalf("pane inventory ran %d times, want 1:\n%s", got, commandLines(commands))
	}
	for _, lookup := range runner.Lookups() {
		if lookup == "claude" {
			t.Fatalf("Claude executable was looked up: %#v", runner.Lookups())
		}
	}
	for _, command := range commands {
		if command.Name == "claude" {
			t.Fatalf("Claude executable was run: %#v", command)
		}
	}
	if len(agents) != 5 {
		t.Fatalf("got %d agents: %#v", len(agents), agents)
	}
	if agents[0].Provider != "claude" || agents[0].Status != StatusWaiting || agents[0].Activity.Unix() != waitTime.Unix() {
		t.Fatalf("waiting Claude agent not ranked first: %#v", agents[0])
	}
	if last := agents[len(agents)-1]; last.Status != StatusWorking {
		t.Fatalf("working Claude agent not ranked last: %#v", last)
	}
	// Without statusUpdatedAt, the age comes from the transcript.
	assertAgent(t, agents, Agent{Provider: "claude", Pane: "%1", PID: 100, Status: StatusWaiting, Location: "work:1.1", Path: "/tmp/Path With Spaces", Activity: waitTime})
	assertAgent(t, agents, Agent{Provider: "claude", Pane: "%2", PID: 101, Status: StatusWorking, Location: "claude-two:1.1", Path: home, Activity: now.Add(-5 * time.Minute)})
	assertAgent(t, agents, Agent{Provider: "codex", Pane: "%3", PID: 200, Location: "codex-three:1.1", Path: home + "/Project With Spaces", Activity: newTime})
	assertAgent(t, agents, Agent{Provider: "codex", Pane: "%4", PID: 202, Location: "work:2.1", Path: "/tmp/loose path"})
	assertAgent(t, agents, Agent{Provider: "cursor", Pane: "%5", PID: 300, Location: "cursor-five:1.1", Path: "/tmp/cursor path", Activity: freshChat})
	stdout := &strings.Builder{}
	app.Stdout = stdout
	if err := app.List(t.Context(), "all"); err != nil {
		t.Fatal(err)
	}
	unix := func(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }
	want := "%1\t100\tclaude\twaiting\t" + unix(waitTime) + "\twork:1.1\t/tmp/Path With Spaces\n" +
		"%3\t200\tcodex\tunknown\t" + unix(newTime) + "\tcodex-three:1.1\t" + home + "/Project With Spaces\n" +
		"%5\t300\tcursor\tunknown\t" + unix(freshChat) + "\tcursor-five:1.1\t/tmp/cursor path\n" +
		"%4\t202\tcodex\tunknown\t\twork:2.1\t/tmp/loose path\n" +
		"%2\t101\tclaude\tworking\t" + unix(now.Add(-5*time.Minute)) + "\tclaude-two:1.1\t" + home + "\n"
	if stdout.String() != want {
		t.Fatalf("list mismatch\n got: %q\nwant: %q", stdout.String(), want)
	}
}

func TestDiscoveryTasksOverlap(t *testing.T) {
	entered := make(chan string, 4)
	release := make(chan struct{})
	runner := &fakeRunner{available: map[string]bool{"codex": true}}
	runner.handleCtx = func(ctx context.Context, command Command) (string, error) {
		joined := strings.Join(command.Args, " ")
		name := ""
		switch {
		case command.Name == "ps":
			name = "process"
		case command.Name == "tmux" && strings.HasPrefix(joined, "list-panes"):
			name = "panes"
		case command.Name == "tmux" && strings.Contains(joined, "@codex_agent_process_name"):
			name = "codex"
		}
		if name != "" {
			entered <- name
			select {
			case <-release:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return "", nil
	}
	app := newTestApp(runner, &fakeClock{now: time.Now()}, t.TempDir())
	done := make(chan struct{})
	go func() {
		_ = mustAgents(t, app, "all")
		close(done)
	}()

	seen := make(map[string]bool)
	for len(seen) < 3 {
		select {
		case name := <-entered:
			seen[name] = true
		case <-time.After(time.Second):
			t.Fatalf("tasks did not overlap, entered: %#v\n%s", seen, commandLines(runner.Commands()))
		}
	}
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("discovery did not finish after releasing tasks")
	}
}

func TestCodexBatchesLsofAndKeepsPartialOutput(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	one := filepath.Join(home, "codex", "sessions", "one", "rollout-one.jsonl")
	two := filepath.Join(home, "codex", "sessions", "two", "rollout-two.jsonl")
	for _, path := range []string{one, two} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 7, 14, 12, 0, 0, 0, time.UTC)
	oneTime, twoTime := now.Add(-time.Minute), now.Add(-2*time.Minute)
	if err := os.Chtimes(one, oneTime, oneTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(two, twoTime, twoTime); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{available: map[string]bool{"codex": true, "lsof": true}}
	runner.handle = func(command Command) (string, error) {
		joined := command.Name + " " + strings.Join(command.Args, " ")
		switch {
		case joined == "ps -Ao pid=,ppid=,pgid=,tpgid=,tty=,stat=,lstart=,comm=":
			return "20 1 ttys002 codex\n10 1 ttys001 codex\n", nil
		case strings.HasPrefix(joined, "tmux list-panes"):
			return "/dev/ttys001\t%1\tone\tone:1.1\t/tmp/one\n" +
				"/dev/ttys002\t%2\ttwo\ttwo:1.1\t/tmp/two\n", nil
		case joined == "lsof -a -p 10,20 -Fn":
			return "p10\nn" + one + "\np20\nn" + two + "\n", errors.New("process exited")
		}
		return "", nil
	}
	app := newTestApp(runner, &fakeClock{now: now}, home)
	agents := mustAgents(t, app, "codex")
	assertAgent(t, agents, Agent{Provider: "codex", Pane: "%1", PID: 10, Activity: oneTime, Location: "one:1.1", Path: "/tmp/one"})
	assertAgent(t, agents, Agent{Provider: "codex", Pane: "%2", PID: 20, Activity: twoTime, Location: "two:1.1", Path: "/tmp/two"})
	if got := countCommand(runner.Commands(), "lsof", "-a -p 10,20 -Fn"); got != 1 {
		t.Fatalf("lsof ran %d times, want one batch:\n%s", got, commandLines(runner.Commands()))
	}
}

func TestCursorIdentifiesAgentLeaders(t *testing.T) {
	home := t.TempDir()
	configHome := filepath.Join(home, "Cursor Config")
	t.Setenv("CURSOR_CONFIG_DIR", configHome)
	t.Setenv("XDG_CONFIG_HOME", "")
	launcher, install := installCursor(t, home, "agent")
	chat := filepath.Join(configHome, "chats", "hash", "chat-id", "store.db-wal")
	if err := os.MkdirAll(filepath.Dir(chat), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chat, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	chatTime := now.Add(-5 * time.Minute)
	if err := os.Chtimes(chat, chatTime, chatTime); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{
		available: map[string]bool{"cursor-agent": true, "lsof": true},
		paths:     map[string]string{"cursor-agent": launcher},
	}
	runner.handle = func(command Command) (string, error) {
		joined := command.Name + " " + strings.Join(command.Args, " ")
		switch {
		case joined == "ps -Ao pid=,ppid=,pgid=,tpgid=,tty=,stat=,lstart=,comm=":
			return "10 1 ttys001 /usr/local/bin/agent\n" +
				"400 9 ttys002 " + launcher + "\n" +
				"401 400 ttys002 " + install + "/node\n" +
				"500 1 ttys003 " + launcher + "\n" +
				"600 1 ttys004 " + install + "/node\n" +
				"700 1 ttys005 " + launcher + "\n" +
				"701 700 ttys006 " + install + "/node\n", nil
		case strings.HasPrefix(joined, "tmux list-panes"):
			return "/dev/ttys001\t%1\tstray\tstray:1.1\t/tmp/stray\n" +
				"/dev/ttys002\t%2\tcursor\tcursor:1.1\t/tmp/cursor\n" +
				"/dev/ttys004\t%4\thelper only\thelper:1.1\t/tmp/helper\n" +
				"/dev/ttys006\t%6\tdetached child\tdetached:1.1\t/tmp/detached\n", nil
		case joined == "lsof -a -p 400,401,600,701 -Fn":
			return "p400\np401\nn" + chat + "\np600\np701\n", nil
		}
		return "", nil
	}
	app := newTestApp(runner, &fakeClock{now: now}, home)
	agents := mustAgents(t, app, "cursor")
	if len(agents) != 3 {
		t.Fatalf("got %d agents, want the three agents in panes: %#v", len(agents), agents)
	}
	assertAgent(t, agents, Agent{Provider: "cursor", Pane: "%2", PID: 400, Location: "cursor:1.1", Path: "/tmp/cursor", Activity: chatTime})
	assertAgent(t, agents, Agent{Provider: "cursor", Pane: "%4", PID: 600, Location: "helper:1.1", Path: "/tmp/helper"})
	assertAgent(t, agents, Agent{Provider: "cursor", Pane: "%6", PID: 701, Location: "detached:1.1", Path: "/tmp/detached"})
}

func TestCursorChatsDirPrecedence(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, "config")
	xdg := filepath.Join(home, "xdg")
	tests := []struct {
		name   string
		config string
		xdg    string
		want   string
	}{
		{name: "config", config: " " + config + " ", xdg: xdg, want: filepath.Join(config, "chats")},
		{name: "xdg", xdg: xdg, want: filepath.Join(xdg, "cursor", "chats")},
		{name: "home", want: filepath.Join(home, ".cursor", "chats")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CURSOR_CONFIG_DIR", tt.config)
			t.Setenv("XDG_CONFIG_HOME", tt.xdg)
			t.Setenv("CURSOR_DATA_DIR", filepath.Join(home, "ignored-data"))
			if got := cursorChatsDir(home); got != tt.want {
				t.Fatalf("cursor chats directory: got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCursorHonorsProcessNameOption(t *testing.T) {
	home := t.TempDir()
	launcher, _ := installCursor(t, home, "cursor")
	runner := &fakeRunner{
		available: map[string]bool{launcher: true},
		paths:     map[string]string{launcher: launcher},
	}
	runner.handle = func(command Command) (string, error) {
		joined := command.Name + " " + strings.Join(command.Args, " ")
		switch {
		case joined == "tmux show-option -gqv @cursor_agent_process_name":
			return launcher, nil
		case joined == "ps -Ao pid=,ppid=,pgid=,tpgid=,tty=,stat=,lstart=,comm=":
			return "800 1 ttys001 " + launcher + "\n", nil
		case strings.HasPrefix(joined, "tmux list-panes"):
			return "/dev/ttys001\t%1\trenamed\trenamed:1.1\t/tmp/renamed\n", nil
		}
		return "", nil
	}
	app := newTestApp(runner, &fakeClock{now: time.Now()}, home)
	agents := mustAgents(t, app, "cursor")
	if len(agents) != 1 {
		t.Fatalf("got %d agents, want the renamed launcher: %#v", len(agents), agents)
	}
	assertAgent(t, agents, Agent{Provider: "cursor", Pane: "%1", PID: 800, Location: "renamed:1.1", Path: "/tmp/renamed"})
}

func TestCursorIgnoresUnrelatedProcessesNamedAgent(t *testing.T) {
	home := t.TempDir()
	launcher, _ := installCursor(t, home, "agent")
	stray := filepath.Join(home, "bin", "agent")
	if err := os.MkdirAll(filepath.Dir(stray), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stray, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{
		available: map[string]bool{"cursor-agent": true},
		paths:     map[string]string{"cursor-agent": launcher},
	}
	runner.handle = func(command Command) (string, error) {
		joined := command.Name + " " + strings.Join(command.Args, " ")
		switch {
		case joined == "ps -Ao pid=,ppid=,pgid=,tpgid=,tty=,stat=,lstart=,comm=":
			return "900 1 ttys001 " + stray + "\n901 1 ttys002 /missing/bin/agent\n" +
				"902 1 ttys003 /tmp/cursor-agent/versions/old/node\n", nil
		case strings.HasPrefix(joined, "tmux list-panes"):
			return "/dev/ttys001\t%1\tstray\tstray:1.1\t/tmp/stray\n" +
				"/dev/ttys002\t%2\tgone\tgone:1.1\t/tmp/gone\n" +
				"/dev/ttys003\t%3\tunrelated\tunrelated:1.1\t/tmp/unrelated\n", nil
		}
		return "", nil
	}
	app := newTestApp(runner, &fakeClock{now: time.Now()}, home)
	if agents := mustAgents(t, app, "cursor"); len(agents) != 0 {
		t.Fatalf("processes outside a Cursor installation were reported: %#v", agents)
	}
}

func assertAgent(t *testing.T, agents []Agent, want Agent) {
	t.Helper()
	for _, got := range agents {
		if got.Provider == want.Provider && got.Pane == want.Pane {
			if !got.Activity.Equal(want.Activity) {
				t.Fatalf("activity mismatch: got %v, want %v", got.Activity, want.Activity)
			}
			got.Activity = want.Activity
			if want.Identity == "" {
				got.Identity = ""
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("agent mismatch\n got: %#v\nwant: %#v", got, want)
			}
			return
		}
	}
	t.Fatalf("agent not found: %#v", want)
}

func TestProviderDegradation(t *testing.T) {
	runner := &fakeRunner{available: map[string]bool{"codex": true}}
	runner.handle = func(command Command) (string, error) {
		if command.Name == "ps" {
			return "200 1 ttys001 codex\n", nil
		}
		if command.Name == "tmux" && len(command.Args) > 0 && command.Args[0] == "list-panes" {
			return "/dev/ttys001\t%1\twork\twork:1.1\t/tmp/work\n", nil
		}
		return "", nil
	}
	app := newTestApp(runner, &fakeClock{now: time.Now()}, t.TempDir())
	agents := mustAgents(t, app, "all")
	if len(agents) != 1 || agents[0].Provider != "codex" || !agents[0].Activity.IsZero() {
		t.Fatalf("malformed Claude or missing lsof affected Codex: %#v", agents)
	}
	runner.available["codex"] = false
	if got := mustAgents(t, app, "codex"); len(got) != 0 {
		t.Fatalf("missing provider command should disable provider: %#v", got)
	}
}

func TestClaudeDiscoveryDoesNotUseClaudeExecutable(t *testing.T) {
	runner := &fakeRunner{}
	app := newTestApp(runner, &fakeClock{now: time.Now()}, t.TempDir())

	if agents := mustAgents(t, app, "claude"); len(agents) != 0 {
		t.Fatalf("unexpected Claude agents: %#v", agents)
	}
	for _, lookup := range runner.Lookups() {
		if lookup == "claude" {
			t.Fatalf("Claude executable was looked up: %#v", runner.Lookups())
		}
	}
	commands := runner.Commands()
	for _, command := range commands {
		if command.Name == "claude" {
			t.Fatalf("Claude executable was run: %#v", command)
		}
	}
	for _, command := range commands {
		if command.Name == "tmux" && len(command.Args) > 0 && command.Args[0] == "show-option" {
			t.Fatalf("Claude discovery queried a tmux option:\n%s", commandLines(commands))
		}
	}
}

func TestSplitShellWords(t *testing.T) {
	got, err := SplitShellWords(`--border "rounded border" --prompt=Agent\ Picker\>\ `)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--border", "rounded border", "--prompt=Agent Picker> "}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	for _, value := range []string{"--bind 'unterminated", "--preview=$(uname)", "--preview=`uname`"} {
		if _, err := SplitShellWords(value); err == nil {
			t.Fatalf("expected %q to be rejected", value)
		}
	}
}

func TestListRows(t *testing.T) {
	agents := []Agent{
		{Provider: "claude", Pane: "%1", PID: 1, Identity: "id", Status: StatusIdle, Location: "work:1.1", Path: "/home/me/one", Activity: time.Unix(940, 0)},
		{Provider: "codex", Pane: "%2", PID: 2, Identity: "id", Location: "codex-two:1.1", Path: "/tmp/path with spaces"},
	}
	want := "%1\t1\tclaude\tidle\t940\twork:1.1\t/home/me/one\n" +
		"%2\t2\tcodex\tunknown\t\tcodex-two:1.1\t/tmp/path with spaces\n"
	if got := listRows(agents); got != want {
		t.Fatalf("rows mismatch\n got: %q\nwant: %q", got, want)
	}
	if got := listRows(nil); got != "" {
		t.Fatalf("no agents gave %q", got)
	}
}

func TestPickerRows(t *testing.T) {
	now := time.Unix(1_000, 0)
	agents := []Agent{
		{Provider: "claude", Pane: "%1", PID: 1, Identity: "id-one", Status: StatusIdle, Location: "work:1.1", Path: "/home/me/one", Activity: time.Unix(940, 0)},
		{Provider: "claude", Pane: "%3", PID: 3, Identity: "id-three", Status: StatusWaiting, Location: "work:2.1", Path: "/tmp/three", Activity: time.Unix(820, 0)},
		{Provider: "codex", Pane: "%2", PID: 2, Identity: "id-two", Location: "codex-two:1.1", Path: "/home/me"},
	}
	rows := strings.Split(strings.TrimSuffix(pickerRows(agents, now, "/home/me"), "\n"), "\n")
	want := []string{
		"%1\t1\tclaude\tid-one\t%1\tclaude\t\x1b[32midle\x1b[0m   \t   1m\twork:1.1     \t~/one     ",
		"%3\t3\tclaude\tid-three\t%3\tclaude\t\x1b[33mwaiting\x1b[0m\t   3m\twork:2.1     \t/tmp/three",
		"%2\t2\tcodex\tid-two\t%2\tcodex \t\x1b[90munknown\x1b[0m\t    -\tcodex-two:1.1\t~         ",
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("rows mismatch\n got: %#v\nwant: %#v", rows, want)
	}
	for _, row := range rows {
		fields := strings.Split(row, "\t")
		if len(fields) != 10 {
			t.Fatalf("row has %d TSV fields, want 10: %q", len(fields), row)
		}
		starts := terminalFieldStarts(fields[8:])
		if starts[1] != 16 {
			t.Fatalf("unaligned path column in %q: %d", row, starts[1])
		}
	}
	if got := pickerRows(nil, now, "/home/me"); got != "" {
		t.Fatalf("no agents gave %q", got)
	}
}

func terminalFieldStarts(fields []string) []int {
	starts := make([]int, len(fields))
	column := 0
	for i, field := range fields {
		starts[i] = column
		column += len([]rune(field))
		if i < len(fields)-1 {
			column = (column/8 + 1) * 8
		}
	}
	return starts
}

func TestCLICommandsAndProviders(t *testing.T) {
	for _, command := range []string{"popup", "select", "list"} {
		for _, dash := range []string{"-provider", "--provider"} {
			for _, provider := range []string{"all", "claude", "codex", "cursor"} {
				name := command + "/" + dash + "/" + provider
				t.Run(name, func(t *testing.T) {
					runner := &fakeRunner{available: map[string]bool{"tmux": true, "fzf": true, "codex": true, "cursor-agent": true}}
					runner.handle = func(command Command) (string, error) {
						out, _ := fakeAgentResponse(command)
						return out, nil
					}
					app := newTestApp(runner, &fakeClock{now: time.Now()}, t.TempDir())
					stdout, stderr := &strings.Builder{}, &strings.Builder{}
					app.Stdout, app.Stderr = stdout, stderr
					args := []string{command, dash, provider}
					if command == "popup" {
						args = append(args, "client-one")
					}
					if code := app.Main(t.Context(), args); code != 0 {
						t.Fatalf("exit code %d; stderr:\n%s", code, stderr)
					}
					commands := runner.Commands()
					calls := commandLines(commands)
					switch command {
					case "popup":
						// The fixture has no Claude agents, so that popup only shows a message.
						if provider == "claude" {
							if strings.Contains(calls, "display-popup") || !strings.Contains(calls, "display-message -c client-one agent-picker: no running Claude agents found") {
								t.Fatalf("popup did not report no Claude agents:\n%s", calls)
							}
							break
						}
						want := "display-popup -c client-one"
						if !strings.Contains(calls, want) || !strings.Contains(calls, "select -provider '"+provider+"'") {
							t.Fatalf("popup was not dispatched with provider %q:\n%s", provider, calls)
						}
					case "select":
						if !strings.Contains(calls, "fzf ") || !hasCommandEnv(commands, "fzf", "AGENT_PICKER_PROVIDER", provider) {
							t.Fatalf("select was not dispatched with provider %q:\n%s", provider, calls)
						}
					case "list":
						wantCodex := provider == "all" || provider == "codex"
						wantCursor := provider == "all" || provider == "cursor"
						if strings.Contains(calls, "claude agents --json") ||
							!strings.Contains(calls, "ps -Ao pid=,ppid=,pgid=,tpgid=,tty=,stat=,lstart=,comm=") ||
							strings.Contains(calls, "@codex_agent_process_name") != wantCodex ||
							strings.Contains(calls, "@cursor_agent_process_name") != wantCursor {
							t.Fatalf("list was not dispatched with provider %q:\n%s", provider, calls)
						}
					}
				})
			}
		}
	}
}

func TestCLIPopupOptionalClient(t *testing.T) {
	runner := &fakeRunner{available: map[string]bool{"tmux": true, "fzf": true, "codex": true}}
	runner.handle = func(command Command) (string, error) {
		out, _ := fakeAgentResponse(command)
		return out, nil
	}
	app := newTestApp(runner, &fakeClock{}, t.TempDir())
	app.Stdout, app.Stderr = &strings.Builder{}, &strings.Builder{}
	if code := app.Main(t.Context(), []string{"popup"}); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if calls := commandLines(runner.Commands()); strings.Contains(calls, "display-popup -c") {
		t.Fatalf("popup without client unexpectedly used -c:\n%s", calls)
	}
}

func TestCLIHelp(t *testing.T) {
	for _, command := range []string{"popup", "select", "list", "rows", "version"} {
		for _, help := range []string{"-h", "--help"} {
			t.Run(command+"/"+help, func(t *testing.T) {
				runner := &fakeRunner{available: map[string]bool{"tmux": true, "fzf": true}}
				app := newTestApp(runner, &fakeClock{}, t.TempDir())
				stderr := &strings.Builder{}
				app.Stdout, app.Stderr = &strings.Builder{}, stderr
				if code := app.Main(t.Context(), []string{command, help}); code != 0 {
					t.Fatalf("exit code %d; stderr:\n%s", code, stderr)
				}
				if !strings.Contains(stderr.String(), "Usage: agent-picker "+command) {
					t.Fatalf("missing command usage:\n%s", stderr)
				}
				if commands := runner.Commands(); len(commands) != 0 {
					t.Fatalf("help executed commands:\n%s", commandLines(commands))
				}
				if lookups := runner.Lookups(); len(lookups) != 0 {
					t.Fatalf("help looked up external tools: %#v", lookups)
				}
			})
		}
	}
}

func TestCLIMalformedInput(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "missing command", want: "missing command"},
		{name: "unknown command", args: []string{"bogus"}, want: "unknown command"},
		{name: "old implicit popup", args: []string{"client-one"}, want: "unknown command"},
		{name: "unknown flag", args: []string{"popup", "-bogus"}, want: "flag provided but not defined"},
		{name: "missing flag value", args: []string{"select", "-provider"}, want: "flag needs an argument"},
		{name: "invalid provider", args: []string{"list", "--provider", "other"}, want: "invalid provider"},
		{name: "select positional", args: []string{"select", "client"}, want: "unexpected argument"},
		{name: "list positional", args: []string{"list", "client"}, want: "unexpected argument"},
		{name: "multiple clients", args: []string{"popup", "one", "two"}, want: "at most one"},
		{name: "flag after client", args: []string{"popup", "client", "-provider", "codex"}, want: "at most one"},
		{name: "removed list flag", args: []string{"popup", "--list"}, want: "flag provided but not defined"},
		{name: "removed identities flag", args: []string{"list", "-identities"}, want: "flag provided but not defined"},
		{name: "rows positional", args: []string{"rows", "client"}, want: "unexpected argument"},
		{name: "removed legacy flag", args: []string{"select", "--legacy-claude"}, want: "flag provided but not defined"},
		{name: "version positional", args: []string{"version", "extra"}, want: "unexpected argument"},
		{name: "unknown version flag", args: []string{"version", "-bogus"}, want: "flag provided but not defined"},
		{name: "unknown terminate flag", args: []string{"terminate", "-bogus"}, want: "flag provided but not defined"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := &fakeRunner{available: map[string]bool{"tmux": true, "fzf": true}}
			app := newTestApp(runner, &fakeClock{}, t.TempDir())
			stderr := &strings.Builder{}
			app.Stdout, app.Stderr = &strings.Builder{}, stderr
			if code := app.Main(t.Context(), tt.args); code != 2 {
				t.Fatalf("exit code %d, want 2; stderr:\n%s", code, stderr)
			}
			if !strings.Contains(stderr.String(), tt.want) || strings.Count(stderr.String(), "Usage") != 1 {
				t.Fatalf("stderr missing %q or usage once:\n%s", tt.want, stderr)
			}
			if commands := runner.Commands(); len(commands) != 0 {
				t.Fatalf("malformed input executed commands:\n%s", commandLines(commands))
			}
			if lookups := runner.Lookups(); len(lookups) != 0 {
				t.Fatalf("malformed input looked up external tools: %#v", lookups)
			}
		})
	}
}

func TestSelectionNavigationAndCancellation(t *testing.T) {
	tests := []struct {
		name        string
		selected    string
		parent      string
		want        []string
		notWant     string
		sessionName string
	}{
		{name: "cancel", notWant: "switch-client"},
		{name: "without parent", selected: "%5\t202\tcodex\tid\t%5\tcodex \tunknown\t    -\twork:3.1\t/tmp\n", sessionName: "work", want: []string{"switch-client -t work", "select-window -t %5", "select-pane -t %5"}},
		{name: "prefixed session", selected: "%4\t200\tcodex\tid\t%4\tcodex \tunknown\t    -\tcodex-four:1.1\t/tmp\n", parent: "outer-client", sessionName: "codex-four", want: []string{"switch-client -c outer-client -t codex-four", "select-window -t %4", "select-pane -t %4"}, notWant: "attach-session"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("AGENT_PICKER_CLIENT", tt.parent)
			runner := &fakeRunner{available: map[string]bool{"tmux": true, "fzf": true, "codex": true}}
			runner.handle = func(command Command) (string, error) {
				joined := strings.Join(command.Args, " ")
				switch {
				case command.Name == "fzf":
					if !strings.Contains(joined, "terminate -provider {3} -pane {1} -pid {2} -identity {4}") || !strings.Contains(joined, "rows -provider") {
						t.Fatalf("termination/reload binding missing: %s", joined)
					}
					return tt.selected, nil
				case strings.HasPrefix(joined, "display-message -p -t %5"):
					return tt.sessionName, nil
				case strings.HasPrefix(joined, "display-message -p -t %4"):
					return tt.sessionName, nil
				}
				if out, ok := fakeAgentResponse(command); ok {
					return out, nil
				}
				return "", nil
			}
			app := newTestApp(runner, &fakeClock{now: time.Now()}, t.TempDir())
			app.Stdout, app.Stderr = &strings.Builder{}, &strings.Builder{}
			if err := app.Select(t.Context(), "codex"); err != nil {
				t.Fatal(err)
			}
			calls := commandLines(runner.Commands())
			for _, want := range tt.want {
				if !strings.Contains(calls, "tmux "+want) {
					t.Fatalf("missing %q in calls:\n%s", want, calls)
				}
			}
			if tt.notWant != "" && strings.Contains(calls, tt.notWant) {
				t.Fatalf("unexpected %q in calls:\n%s", tt.notWant, calls)
			}
		})
	}
}

func TestSelectionStartsFZFBeforeDiscoveryCompletes(t *testing.T) {
	discoveryStarted := make(chan struct{})
	fzfStarted := make(chan struct{})
	releaseDiscovery := make(chan struct{})
	runner := &fakeRunner{available: map[string]bool{"tmux": true, "fzf": true}}
	var discoveryOnce, fzfOnce sync.Once
	runner.handleCtx = func(ctx context.Context, command Command) (string, error) {
		switch command.Name {
		case "ps":
			discoveryOnce.Do(func() { close(discoveryStarted) })
			select {
			case <-releaseDiscovery:
				return "", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		case "fzf":
			fzfOnce.Do(func() { close(fzfStarted) })
			_, err := io.ReadAll(command.Input)
			return "", err
		}
		return "", nil
	}
	app := newTestApp(runner, &fakeClock{now: time.Now()}, t.TempDir())
	app.Stderr = &strings.Builder{}
	done := make(chan struct{})
	go func() {
		if err := app.Select(t.Context(), "claude"); err != nil {
			t.Error(err)
		}
		close(done)
	}()

	for name, started := range map[string]<-chan struct{}{"fzf": fzfStarted, "discovery": discoveryStarted} {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatalf("%s did not start", name)
		}
	}
	select {
	case <-done:
		t.Fatal("selection finished before blocked discovery was released")
	default:
	}
	close(releaseDiscovery)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("selection did not finish")
	}
}

func TestSelectionEscapeCancelsBlockedDiscovery(t *testing.T) {
	discoveryStarted := make(chan struct{})
	discoveryStopped := make(chan struct{})
	runner := &fakeRunner{available: map[string]bool{"tmux": true, "fzf": true}}
	var startedOnce, stoppedOnce sync.Once
	runner.handleCtx = func(ctx context.Context, command Command) (string, error) {
		switch command.Name {
		case "ps":
			startedOnce.Do(func() { close(discoveryStarted) })
			<-ctx.Done()
			stoppedOnce.Do(func() { close(discoveryStopped) })
			return "", ctx.Err()
		case "fzf":
			<-discoveryStarted
			return "", nil
		}
		return "", nil
	}
	app := newTestApp(runner, &fakeClock{now: time.Now()}, t.TempDir())
	app.Stderr = &strings.Builder{}
	done := make(chan struct{})
	go func() {
		if err := app.Select(t.Context(), "claude"); err != nil {
			t.Error(err)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("selection leaked after escape")
	}
	select {
	case <-discoveryStopped:
	case <-time.After(time.Second):
		t.Fatal("blocked discovery subprocess was not canceled")
	}
	if calls := commandLines(runner.Commands()); strings.Contains(calls, "no running Claude agents") {
		t.Fatalf("escape was mistaken for an empty result:\n%s", calls)
	}
}

func TestSelectionReceivesAlignedTSVRows(t *testing.T) {
	runner := &fakeRunner{available: map[string]bool{"tmux": true, "fzf": true, "codex": true}}
	collections := 0
	runner.handle = func(command Command) (string, error) {
		joined := strings.Join(command.Args, " ")
		switch {
		case command.Name == "ps":
			collections++
			return "200 1 ttys001 codex\n201 1 ttys002 codex\n", nil
		case command.Name == "tmux" && strings.HasPrefix(joined, "list-panes"):
			return "/dev/ttys001\t%5\twork\twork:1.1\t/tmp/x\n" +
				"/dev/ttys002\t%6\tcodex-long\tcodex-long:1.1\t/tmp/a much longer path\n", nil
		case command.Name == "fzf":
			if !strings.Contains(joined, "terminate -provider {3} -pane {1} -pid {2} -identity {4}") {
				t.Fatalf("kill binding no longer targets the PID field: %s", joined)
			}
			input, err := io.ReadAll(command.Input)
			if err != nil {
				t.Fatal(err)
			}
			rows := string(input)
			lines := strings.Split(strings.TrimSuffix(rows, "\n"), "\n")
			if len(lines) != 2 {
				t.Fatalf("fzf received %d rows, want 2: %q", len(lines), rows)
			}
			for i, line := range lines {
				fields := strings.Split(line, "\t")
				if len(fields) != 10 {
					t.Fatalf("fzf row %d has %d TSV fields: %q", i, len(fields), line)
				}
				wantPane, wantPID := []string{"%5", "%6"}[i], []string{"200", "201"}[i]
				if fields[0] != wantPane || fields[1] != wantPID || fields[2] != "codex" || len(fields[3]) != 64 {
					t.Fatalf("action fields changed in row %d: %#v", i, fields)
				}
				if len(fields[8]) != len("codex-long:1.1") || len(fields[9]) != len("/tmp/a much longer path") {
					t.Fatalf("presentation fields are not padded to common widths: %#v", fields)
				}
			}
			return lines[0] + "\n", nil
		case command.Name == "tmux" && strings.HasPrefix(joined, "display-message -p -t %5"):
			return "work", nil
		}
		return "", nil
	}
	app := newTestApp(runner, &fakeClock{now: time.Now()}, t.TempDir())
	app.Stdout, app.Stderr = &strings.Builder{}, &strings.Builder{}
	if err := app.Select(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	if collections != 1 {
		t.Fatalf("select collected agents %d times, want 1", collections)
	}
	calls := commandLines(runner.Commands())
	for _, want := range []string{"tmux switch-client -t work", "tmux select-window -t %5", "tmux select-pane -t %5"} {
		if !strings.Contains(calls, want) {
			t.Fatalf("padded fields affected navigation; missing %q in calls:\n%s", want, calls)
		}
	}
}

func TestSelectionFZFOptions(t *testing.T) {
	runner := &fakeRunner{available: map[string]bool{"tmux": true, "fzf": true, "codex": true}}
	runner.handle = func(command Command) (string, error) {
		joined := strings.Join(command.Args, " ")
		if command.Name == "tmux" && joined == "show-option -gqv @agent_fzf_options" {
			return `--prompt "Agent > " --border=rounded`, nil
		}
		if command.Name == "fzf" {
			if !containsArgument(command.Args, "--prompt", "Agent > ") ||
				!containsArgument(command.Args, "--border=rounded", "") {
				t.Fatalf("options were not parsed as arguments: %#v", command.Args)
			}
			if _, ok := command.Env["CLAUDE_AGENT_PICKER"]; ok {
				t.Fatal("removed CLAUDE_AGENT_PICKER environment variable was set")
			}
		}
		if out, ok := fakeAgentResponse(command); ok {
			return out, nil
		}
		return "", nil
	}
	app := newTestApp(runner, &fakeClock{now: time.Now()}, t.TempDir())
	app.Stdout, app.Stderr = &strings.Builder{}, &strings.Builder{}
	if err := app.Select(t.Context(), "all"); err != nil {
		t.Fatal(err)
	}
}

func containsArgument(arguments []string, name, following string) bool {
	for i, argument := range arguments {
		if argument == name && (following == "" || i+1 < len(arguments) && arguments[i+1] == following) {
			return true
		}
	}
	return false
}

func TestPopupOptionsAndPrefixedSessionName(t *testing.T) {
	runner := &fakeRunner{available: map[string]bool{"tmux": true, "fzf": true, "codex": true}}
	runner.handle = func(command Command) (string, error) {
		joined := strings.Join(command.Args, " ")
		switch joined {
		case "show-option -gqv @agent_popup_width":
			return "81%", nil
		case "show-option -gqv @agent_popup_height":
			return "72%", nil
		}
		if out, ok := fakeAgentResponse(command); ok {
			return out, nil
		}
		return "", nil
	}
	app := newTestApp(runner, &fakeClock{now: time.Now()}, t.TempDir())
	app.Stderr = &strings.Builder{}
	if err := app.Popup(t.Context(), "all", "client-one"); err != nil {
		t.Fatal(err)
	}
	calls := commandLines(runner.Commands())
	for _, want := range []string{
		"tmux display-popup -c client-one -w 81% -h 72% -E AGENT_PICKER_CLIENT='client-one' '/bin/agent picker' select -provider 'all'",
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("missing %q in calls:\n%s", want, calls)
		}
	}
	for _, unwanted := range []string{"list-clients", "detach-client"} {
		if strings.Contains(calls, unwanted) {
			t.Fatalf("session name unexpectedly caused %q:\n%s", unwanted, calls)
		}
	}
}

func TestPopupNoHost(t *testing.T) {
	runner := &fakeRunner{available: map[string]bool{"tmux": true, "fzf": true, "codex": true}}
	runner.handle = func(command Command) (string, error) {
		out, _ := fakeAgentResponse(command)
		return out, nil
	}
	app := newTestApp(runner, &fakeClock{}, t.TempDir())
	app.Stderr = &strings.Builder{}
	if err := app.Popup(t.Context(), "all", ""); err != nil {
		t.Fatal(err)
	}
	calls := commandLines(runner.Commands())
	if strings.Contains(calls, "display-popup -c") || !strings.Contains(calls, "tmux display-popup -w 90% -h 90%") {
		t.Fatalf("no-host popup arguments are wrong:\n%s", calls)
	}
}

func TestPopupWithNoAgentsOnlyShowsMessage(t *testing.T) {
	for _, client := range []string{"client-one", ""} {
		t.Run("client="+client, func(t *testing.T) {
			runner := &fakeRunner{available: map[string]bool{"tmux": true, "fzf": true}}
			args := []string{"popup", "-provider", "codex"}
			wantMessage := "tmux display-message agent-picker: no running Codex agents found"
			if client != "" {
				args = append(args, client)
				wantMessage = "tmux display-message -c client-one agent-picker: no running Codex agents found"
			}
			code, _, stderr := runMain(t, runner, args...)
			if code != 0 || stderr != "" {
				t.Fatalf("code=%d stderr=%q", code, stderr)
			}
			calls := commandLines(runner.Commands())
			if !strings.Contains(calls, wantMessage) {
				t.Fatalf("missing %q in calls:\n%s", wantMessage, calls)
			}
			for _, unwanted := range []string{"display-popup", "set-option"} {
				if strings.Contains(calls, unwanted) {
					t.Fatalf("popup unexpectedly called %q:\n%s", unwanted, calls)
				}
			}
		})
	}
}

func TestEmptySelectClosesFZFAndMessagesOriginatingClient(t *testing.T) {
	tests := []struct {
		provider string
		message  string
	}{
		{provider: "all", message: "agent-picker: no running agents found"},
		{provider: "claude", message: "agent-picker: no running Claude agents found"},
		{provider: "codex", message: "agent-picker: no running Codex agents found"},
		{provider: "cursor", message: "agent-picker: no running Cursor agents found"},
	}
	for _, tt := range tests {
		t.Run(tt.provider, func(t *testing.T) {
			t.Setenv("AGENT_PICKER_CLIENT", "origin-client")
			runner := &fakeRunner{available: map[string]bool{
				"tmux": true, "fzf": true, "codex": true, "cursor-agent": true,
			}}
			runner.handle = func(command Command) (string, error) {
				if command.Name == "fzf" {
					_, err := io.ReadAll(command.Input)
					return "", err
				}
				return "", nil
			}
			app := newTestApp(runner, &fakeClock{}, t.TempDir())
			app.Stderr = &strings.Builder{}
			if err := app.Select(t.Context(), tt.provider); err != nil {
				t.Fatal(err)
			}
			calls := commandLines(runner.Commands())
			if !strings.Contains(calls, "tmux display-message -c origin-client "+tt.message) {
				t.Fatalf("missing empty-state message:\n%s", calls)
			}
			if !hasCommandEnv(runner.Commands(), "fzf", "AGENT_PICKER_PROVIDER", tt.provider) {
				t.Fatalf("empty select did not start fzf:\n%s", calls)
			}
			if strings.Contains(calls, "@agent_parent") || strings.Contains(calls, "set-option") {
				t.Fatalf("empty select mutated or read global state:\n%s", calls)
			}
		})
	}
}

func TestEmptyListIsSilentAndSuccessful(t *testing.T) {
	runner := &fakeRunner{available: map[string]bool{}}
	app := newTestApp(runner, &fakeClock{}, t.TempDir())
	stdout, stderr := &strings.Builder{}, &strings.Builder{}
	app.Stdout, app.Stderr = stdout, stderr
	if code := app.Main(t.Context(), []string{"list", "-provider", "all"}); code != 0 {
		t.Fatalf("exit code %d; stderr:\n%s", code, stderr)
	}
	if stdout.Len() != 0 {
		t.Fatalf("empty list wrote output: %q", stdout.String())
	}
}

func commandLines(commands []Command) string {
	var lines []string
	for _, command := range commands {
		lines = append(lines, command.Name+" "+strings.Join(command.Args, " "))
	}
	return strings.Join(lines, "\n")
}

func hasCommand(commands []Command, name, args string) bool {
	for _, command := range commands {
		if command.Name == name && strings.Join(command.Args, " ") == args {
			return true
		}
	}
	return false
}

func hasCommandEnv(commands []Command, name, key, value string) bool {
	for _, command := range commands {
		if command.Name == name && command.Env[key] == value {
			return true
		}
	}
	return false
}

func countCommand(commands []Command, name, args string) int {
	count := 0
	for _, command := range commands {
		if command.Name == name && strings.Join(command.Args, " ") == args {
			count++
		}
	}
	return count
}

func countCommandPrefix(commands []Command, name, argsPrefix string) int {
	count := 0
	for _, command := range commands {
		if command.Name == name && strings.HasPrefix(strings.Join(command.Args, " "), argsPrefix) {
			count++
		}
	}
	return count
}

func mustAgents(t *testing.T, app *App, provider string) []Agent {
	t.Helper()
	agents, err := app.Agents(t.Context(), provider)
	if err != nil {
		t.Fatal(err)
	}
	return agents
}

func mustCollect(t *testing.T, collect func(context.Context, *discoveryInventory) ([]Agent, error), inventory *discoveryInventory) []Agent {
	t.Helper()
	agents, err := collect(t.Context(), inventory)
	if err != nil {
		t.Fatal(err)
	}
	return agents
}
