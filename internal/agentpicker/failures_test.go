package agentpicker

import (
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// exitStatus stands in for an *exec.ExitError.
type exitStatus int

func (e exitStatus) Error() string { return "exit status " + strconv.Itoa(int(e)) }
func (e exitStatus) ExitCode() int { return int(e) }

// failingRunner serves the usual agent fixture, except that commands whose
// name and arguments start with a key of fail write the value to stderr and
// exit 1. fzf returns selected and fzfErr after reading its input.
func failingRunner(fail map[string]string, selected string, fzfErr error) *fakeRunner {
	runner := &fakeRunner{available: map[string]bool{"tmux": true, "fzf": true, "codex": true}}
	runner.handle = func(command Command) (string, error) {
		joined := command.Name + " " + strings.Join(command.Args, " ")
		for prefix, detail := range fail {
			if strings.HasPrefix(joined, prefix) {
				if command.Stderr != nil {
					_, _ = io.WriteString(command.Stderr, detail+"\n")
				}
				return "", exitStatus(1)
			}
		}
		switch {
		case command.Name == "fzf":
			if _, err := io.ReadAll(command.Input); err != nil {
				return "", err
			}
			return selected, fzfErr
		case strings.HasPrefix(joined, "tmux display-message -p"):
			return "codex-project\n", nil
		}
		out, _ := fakeAgentResponse(command)
		return out, nil
	}
	return runner
}

func runMain(t *testing.T, runner *fakeRunner, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	app := newTestApp(runner, &fakeClock{now: time.Now()}, t.TempDir())
	out, errOut := &strings.Builder{}, &strings.Builder{}
	app.Stdout, app.Stderr = out, errOut
	code = app.Main(t.Context(), args)
	return code, out.String(), errOut.String()
}

func messages(runner *fakeRunner) []string {
	var shown []string
	for _, command := range runner.Commands() {
		args := command.Args
		if command.Name == "tmux" && len(args) > 0 && args[0] == "display-message" && !strings.HasPrefix(strings.Join(args, " "), "display-message -p") {
			shown = append(shown, args[len(args)-1])
		}
	}
	return shown
}

func TestDiscoveryFailuresAreErrors(t *testing.T) {
	for _, tt := range []struct {
		name, prefix, detail, want string
	}{
		{name: "ps", prefix: "ps -Ao", detail: "ps: not permitted", want: "list processes: ps: not permitted"},
		{name: "tmux panes", prefix: "tmux list-panes", detail: "no server running on /tmp/tmux/default", want: "list tmux panes: no server running on /tmp/tmux/default"},
		{name: "tmux option", prefix: "tmux show-option -gqv @codex_agent_process_name", detail: "lost server", want: "read tmux option @codex_agent_process_name: lost server"},
		{name: "silent failure", prefix: "ps -Ao", want: "list processes: exit status 1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app := newTestApp(failingRunner(map[string]string{tt.prefix: tt.detail}, "", nil), &fakeClock{now: time.Now()}, t.TempDir())
			agents, err := app.Agents(t.Context(), "all")
			if err == nil || err.Error() != tt.want {
				t.Fatalf("agents=%#v err=%v, want %q", agents, err, tt.want)
			}
			if code, ok := exitCode(err); !ok || code != 1 {
				t.Fatalf("exit status lost from %v", err)
			}
		})
	}
}

func TestMissingOptionalToolsAreNotErrors(t *testing.T) {
	// No provider executables and no lsof: nothing to find, but nothing failed.
	runner := failingRunner(map[string]string{"lsof": "lsof: failed"}, "", nil)
	runner.available = map[string]bool{"tmux": true}
	agents, err := newTestApp(runner, &fakeClock{now: time.Now()}, t.TempDir()).Agents(t.Context(), "all")
	if err != nil || len(agents) != 0 {
		t.Fatalf("agents=%#v err=%v", agents, err)
	}
	runner.available = map[string]bool{"tmux": true, "codex": true, "lsof": true}
	agents, err = newTestApp(runner, &fakeClock{now: time.Now()}, t.TempDir()).Agents(t.Context(), "codex")
	if err != nil || len(agents) != 1 || !agents[0].Activity.IsZero() {
		t.Fatalf("failing lsof should only leave activity unknown: agents=%#v err=%v", agents, err)
	}
}

func TestListFailure(t *testing.T) {
	for _, command := range []string{"list", "rows"} {
		code, stdout, stderr := runMain(t, failingRunner(map[string]string{"tmux list-panes": "no server running"}, "", nil), command)
		if code != exitFailure || stdout != "" || stderr != "agent-picker: list tmux panes: no server running\n" {
			t.Fatalf("%s: code=%d stdout=%q stderr=%q", command, code, stdout, stderr)
		}
	}
}

func TestSelectFailures(t *testing.T) {
	tests := []struct {
		name     string
		fail     map[string]string
		missing  string
		selected string
		fzfErr   error
		want     string // empty when select succeeds
	}{
		{name: "discovery", fail: map[string]string{"ps -Ao": "ps: denied"}, want: "agent-picker: list processes: ps: denied"},
		{name: "missing fzf", missing: "fzf", want: "agent-picker: fzf is required"},
		{name: "fzf option", fail: map[string]string{"tmux show-option -gqv @agent_fzf_options": "lost server"}, want: "agent-picker: read tmux option @agent_fzf_options: lost server"},
		{name: "fzf error", fzfErr: exitStatus(2), want: "agent-picker: fzf failed: exit status 2"},
		{name: "fzf killed", fzfErr: exitStatus(-1), want: "agent-picker: fzf failed: exit status -1"},
		{name: "jump", selected: "%9\t200\tcodex\tid\n", fail: map[string]string{"tmux select-window": "can't find window: %9"}, want: "agent-picker: jump to pane %9: can't find window: %9"},
		{name: "malformed selection", selected: "query\n", want: `agent-picker: unexpected selection from fzf: "query"`},
		{name: "fzf no match", fzfErr: exitStatus(1)},
		{name: "fzf cancelled", fzfErr: exitStatus(130)},
		{name: "jumped", selected: "%9\t200\tcodex\tid\n"},
	}
	for _, tt := range tests {
		for _, inPopup := range []bool{true, false} {
			t.Run(tt.name+"/popup="+strconv.FormatBool(inPopup), func(t *testing.T) {
				if inPopup {
					t.Setenv("AGENT_PICKER_CLIENT", "origin")
				}
				runner := failingRunner(tt.fail, tt.selected, tt.fzfErr)
				if tt.missing != "" {
					runner.available[tt.missing] = false
				}
				code, _, stderr := runMain(t, runner, "select")
				shown := messages(runner)
				switch {
				case tt.want == "":
					if code != 0 || stderr != "" || len(shown) != 0 {
						t.Fatalf("code=%d stderr=%q messages=%q", code, stderr, shown)
					}
				case inPopup:
					if code != exitReported || stderr != "" || len(shown) != 1 || shown[0] != tt.want {
						t.Fatalf("code=%d stderr=%q messages=%q, want one message %q", code, stderr, shown, tt.want)
					}
					if !hasCommand(runner.Commands(), "tmux", "display-message -c origin "+tt.want) {
						t.Fatalf("message not sent to the originating client:\n%s", commandLines(runner.Commands()))
					}
				default:
					if code != exitFailure || stderr != tt.want+"\n" || len(shown) != 0 {
						t.Fatalf("code=%d stderr=%q messages=%q", code, stderr, shown)
					}
				}
			})
		}
	}
}

func TestSelectDiscoveryFailureStopsFZF(t *testing.T) {
	t.Setenv("AGENT_PICKER_CLIENT", "origin")
	fzfStopped := make(chan struct{})
	runner := &fakeRunner{available: map[string]bool{"tmux": true, "fzf": true}}
	runner.handleCtx = func(ctx context.Context, command Command) (string, error) {
		switch command.Name {
		case "ps":
			return "", exitStatus(1)
		case "fzf":
			<-ctx.Done()
			close(fzfStopped)
			return "", exitStatus(-1)
		}
		return "", nil
	}
	code, _, _ := runMain(t, runner, "select")
	select {
	case <-fzfStopped:
	default:
		t.Fatal("fzf was not stopped")
	}
	if shown := messages(runner); code != exitReported || len(shown) != 1 || shown[0] != "agent-picker: list processes: exit status 1" {
		t.Fatalf("code=%d messages=%q", code, shown)
	}
}

func TestSelectNoAgents(t *testing.T) {
	for _, inPopup := range []bool{true, false} {
		t.Run("popup="+strconv.FormatBool(inPopup), func(t *testing.T) {
			if inPopup {
				t.Setenv("AGENT_PICKER_CLIENT", "origin")
			}
			// fzf is stopped once discovery finds nothing, which is not a failure.
			runner := failingRunner(nil, "", exitStatus(-1))
			runner.available["codex"] = false
			code, _, stderr := runMain(t, runner, "select", "-provider", "codex")
			want := "agent-picker: no running Codex agents found"
			shown := messages(runner)
			if inPopup && (code != 0 || stderr != "" || len(shown) != 1 || shown[0] != want) {
				t.Fatalf("popup: code=%d stderr=%q messages=%q", code, stderr, shown)
			}
			if !inPopup && (code != 0 || stderr != want+"\n" || len(shown) != 0) {
				t.Fatalf("command line: code=%d stderr=%q messages=%q", code, stderr, shown)
			}
		})
	}
}

func TestSelectUndeliverableMessage(t *testing.T) {
	t.Setenv("AGENT_PICKER_CLIENT", "origin")
	runner := failingRunner(map[string]string{"ps -Ao": "ps: denied", "tmux display-message -c": "can't find client: origin"}, "", nil)
	code, _, stderr := runMain(t, runner, "select")
	want := "agent-picker: list processes: ps: denied\nagent-picker: show tmux message: can't find client: origin\n"
	if code != exitFailure || stderr != want {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestPopupFailures(t *testing.T) {
	tests := []struct {
		name       string
		client     string
		missing    string
		fail       map[string]string
		fzfOptions string
		popupErr   error
		code       int
		stderr     string
		messages   []string
	}{
		{name: "select reported", client: "origin", popupErr: exitStatus(exitReported)},
		{name: "select reported without client", popupErr: exitStatus(exitReported), code: exitFailure},
		{name: "popup failed", client: "origin", fail: map[string]string{"tmux display-popup": "can't open popup"},
			messages: []string{"agent-picker: open popup: can't open popup"}},
		{name: "popup failed without client", fail: map[string]string{"tmux display-popup": "can't open popup"},
			code: exitFailure, stderr: "agent-picker: open popup: can't open popup\n"},
		{name: "select failed silently", client: "origin", popupErr: exitStatus(1),
			messages: []string{"agent-picker: open popup: exit status 1"}},
		{name: "popup option", client: "origin", fail: map[string]string{"tmux show-option -gqv @agent_popup_width": "lost server"},
			messages: []string{"agent-picker: read tmux option @agent_popup_width: lost server"}},
		{name: "fzf option", client: "origin", fail: map[string]string{"tmux show-option -gqv @agent_fzf_options": "lost server"},
			messages: []string{"agent-picker: read tmux option @agent_fzf_options: lost server"}},
		{name: "invalid fzf options", client: "origin", fzfOptions: "--bind='x",
			messages: []string{"agent-picker: invalid fzf options: unterminated quote or escape"}},
		{name: "discovery", client: "origin", fail: map[string]string{"ps -Ao": "ps: denied"},
			messages: []string{"agent-picker: list processes: ps: denied"}},
		{name: "discovery without client", fail: map[string]string{"ps -Ao": "ps: denied"},
			code: exitFailure, stderr: "agent-picker: list processes: ps: denied\n"},
		{name: "missing fzf", client: "origin", missing: "fzf", messages: []string{"agent-picker: fzf is required"}},
		{name: "missing fzf without client", missing: "fzf", code: exitFailure, stderr: "agent-picker: fzf is required\n"},
		{name: "no agents undeliverable", client: "origin", missing: "codex", fail: map[string]string{"tmux display-message": "no client"},
			code: exitFailure, stderr: "agent-picker: no running agents found\nagent-picker: show tmux message: no client\n",
			messages: []string{"agent-picker: no running agents found"}},
		{name: "undeliverable", client: "origin", fail: map[string]string{"tmux display-popup": "no client", "tmux display-message": "no client"},
			code: exitFailure, stderr: "agent-picker: open popup: no client\nagent-picker: show tmux message: no client\n",
			messages: []string{"agent-picker: open popup: no client"}},
		{name: "missing tmux", missing: "tmux", code: exitFailure, stderr: "agent-picker: tmux is required\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := failingRunner(tt.fail, "", nil)
			if tt.missing != "" {
				runner.available[tt.missing] = false
			}
			fallback := runner.handle
			runner.handle = func(command Command) (string, error) {
				joined := strings.Join(command.Args, " ")
				switch {
				case tt.popupErr != nil && strings.HasPrefix(joined, "display-popup"):
					return "", tt.popupErr
				case tt.fzfOptions != "" && joined == "show-option -gqv @agent_fzf_options":
					return tt.fzfOptions, nil
				}
				return fallback(command)
			}
			args := []string{"popup"}
			if tt.client != "" {
				args = append(args, tt.client)
			}
			code, _, stderr := runMain(t, runner, args...)
			shown := messages(runner)
			if code != tt.code || stderr != tt.stderr || strings.Join(shown, "\n") != strings.Join(tt.messages, "\n") {
				t.Fatalf("code=%d stderr=%q messages=%q", code, stderr, shown)
			}
		})
	}
}

func TestTerminateReportsInspectionFailures(t *testing.T) {
	original := foregroundProcess(100, 1, "codex")
	for _, tt := range []struct {
		name    string
		sample  func() (string, error)
		wantErr string
	}{
		{name: "exited", sample: func() (string, error) { return "", exitStatus(1) }, wantErr: "agent changed"},
		{name: "ps failed", sample: func() (string, error) { return "", errors.New("ps crashed") }, wantErr: "inspect process 100: ps crashed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := &fakeRunner{available: map[string]bool{"codex": true}, argv: map[int][]string{100: {"codex"}}}
			r.handle = func(c Command) (string, error) {
				switch {
				case c.Name == "ps" && c.Args[0] == "-p":
					return tt.sample()
				case c.Name == "ps":
					return processLine(original), nil
				case c.Name == "tmux" && c.Args[0] == "list-panes":
					return "/dev/ttys001\t%1\twork\twork:1.0\t/project\n", nil
				case c.Name == "kill":
					t.Error("signalled after a failed check")
				}
				return "", nil
			}
			err := newTestApp(r, &fakeClock{}, t.TempDir()).terminate(t.Context(), "codex", "%1", 100, original.identity())
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err=%v, want %q", err, tt.wantErr)
			}
		})
	}

	r := failingRunner(map[string]string{"tmux list-panes": "no server running"}, "", nil)
	code, _, stderr := runMain(t, r, "terminate", "-provider", "codex", "-pane", "%1", "-pid", "100", "-identity", original.identity())
	if want := "agent-picker: list tmux panes: no server running\n"; code != exitFailure || stderr != want {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestPickerClosesWhenEmptyOnlyWithSupportingFZF(t *testing.T) {
	for _, tt := range []struct {
		version string
		want    bool
	}{
		{"0.75.0 (Homebrew)", true},
		{"0.46.0 (devel)", true},
		{"1.2", true},
		{"0.45.3 (debian)", false},
		{"0.44.1", false},
		{"", false},
		{"fzf", false},
	} {
		t.Run(tt.version, func(t *testing.T) {
			runner := failingRunner(nil, "", exitStatus(130))
			runner.fzfVersion = tt.version
			if code, _, stderr := runMain(t, runner, "select"); code != 0 {
				t.Fatalf("code=%d stderr=%q", code, stderr)
			}
			var picker []string
			for _, command := range runner.Commands() {
				if command.Name == "fzf" && command.Input != nil {
					picker = command.Args
				}
			}
			if got := slices.Contains(picker, closeWhenEmptyBinding); got != tt.want {
				t.Fatalf("binding present=%v, want %v: %q", got, tt.want, picker)
			}
			if joined := strings.Join(picker, " "); strings.Contains(joined, "sleep") ||
				!strings.Contains(joined, `)+reload("$AGENT_PICKER" rows -provider "$AGENT_PICKER_PROVIDER")`) {
				t.Fatalf("terminate does not reload at once: %s", joined)
			}
		})
	}
}

// fzf closes once a reload leaves it with no rows, so a failed reload must
// not go unexplained.
func TestRowsFailureIsShownInTmux(t *testing.T) {
	t.Setenv("AGENT_PICKER_CLIENT", "origin")
	runner := failingRunner(map[string]string{"tmux list-panes": "no server running"}, "", nil)
	code, _, stderr := runMain(t, runner, "rows")
	want := "agent-picker: list tmux panes: no server running"
	if code != exitFailure || stderr != want+"\n" || strings.Join(messages(runner), "\n") != want {
		t.Fatalf("code=%d stderr=%q messages=%q", code, stderr, messages(runner))
	}
}
