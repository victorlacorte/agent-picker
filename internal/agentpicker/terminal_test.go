package agentpicker

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestTerminateLeavesTerminalUsable(t *testing.T) {
	original := foregroundProcess(100, 1, "codex")
	reused := original
	reused.started = reused.started.Add(time.Minute)
	suspended := original
	suspended.state = "T"
	running := func() (string, error) { return processLine(original), nil }
	gone := func() (string, error) { return "", exitStatus(1) }
	for _, tt := range []struct {
		name string
		// reset and signalled answer ps -p after the modes are reset and after
		// the signal.
		reset, signalled func() (string, error)
		resetErr, killed error
		want             []string
	}{
		{name: "exits", reset: running, signalled: gone, want: []string{"reset", "kill", "cursor"}},
		{name: "reset fails", reset: running, signalled: gone, resetErr: exitStatus(1), want: []string{"reset", "kill", "cursor"}},
		{name: "ignores SIGTERM", reset: running, signalled: running, want: []string{"reset", "kill", "restore"}},
		{name: "signal fails", reset: running, killed: errors.New("denied"), want: []string{"reset", "kill", "restore"}},
		{name: "ps fails", reset: func() (string, error) { return "", errors.New("ps crashed") }, want: []string{"reset", "restore"}},
		{name: "exits during reset", reset: gone, want: []string{"reset"}},
		{name: "replaced during reset", reset: func() (string, error) { return processLine(reused), nil }, want: []string{"reset"}},
		{name: "suspended during reset", reset: func() (string, error) { return processLine(suspended), nil }, want: []string{"reset"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := &fakeRunner{available: map[string]bool{"codex": true}, argv: map[int][]string{100: {"codex"}}}
			var steps []string
			r.handle = func(c Command) (string, error) {
				switch {
				case c.Name == "sh":
					if c.Args[3] != "/dev/"+original.tty {
						t.Errorf("wrong terminal: %q", c.Args)
					}
					switch c.Args[1] {
					case resetModesScript:
						steps = append(steps, "reset")
						if tt.resetErr != nil {
							return "", tt.resetErr
						}
						return "raw:modes\n", nil
					case restoreModesScript:
						steps = append(steps, "restore")
						if c.Args[4] != "raw:modes" {
							t.Errorf("restored %q", c.Args[4])
						}
					case showCursorScript:
						steps = append(steps, "cursor")
					}
				case c.Name == "kill":
					steps = append(steps, "kill")
					return "", tt.killed
				case c.Name == "ps" && c.Args[0] == "-p" && slices.Contains(steps, "kill"):
					return tt.signalled()
				case c.Name == "ps" && c.Args[0] == "-p" && len(steps) > 0:
					return tt.reset()
				case c.Name == "ps":
					return processLine(original), nil
				case c.Name == "tmux" && c.Args[0] == "list-panes":
					return "/dev/" + original.tty + "\t%1\twork\twork:1.0\t/project\n", nil
				}
				return "", nil
			}
			err := newTestApp(r, &fakeClock{}, t.TempDir()).terminate(t.Context(), "codex", "%1", 100, original.identity())
			if !slices.Equal(steps, tt.want) {
				t.Fatalf("steps=%q, want %q (err=%v)", steps, tt.want, err)
			}
			if exited := tt.want[len(tt.want)-1] == "cursor"; exited != (err == nil) {
				t.Fatalf("err=%v", err)
			}
		})
	}
}
