package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCodexStatusInTmux(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	// Keep the Unix socket path short even on macOS with a long TMPDIR.
	dir, err := os.MkdirTemp("/tmp", "picker-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "tmux.sock")
	aliasTools(t, dir, "codex", "lsof")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AGENT_PICKER_TEST_AGENT", "1")
	t.Setenv("TMUX", socket+",0,0")
	t.Setenv("TMUX_PANE", "")

	tmux := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("tmux", append([]string{"-S", socket, "-f", "/dev/null"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v\n%s", args, err, out)
		}
		return strings.TrimSuffix(string(out), "\n")
	}
	var rows []string
	for i, tc := range []struct{ title, status string }{
		{"codex | Ready", "idle"},
		{"⠹ codex | Thinking", "working"},
		{"[ ! ] Action Required | project", "waiting"},
		{"⠹ thread name | project", "unknown"},
	} {
		session := fmt.Sprintf("check%d", i)
		// Multiple command arguments make tmux exec the fake directly, so
		// pane_pid is the PID that the picker must discover.
		agent := tmux("new-session", "-d", "-s", session, "-c", "/", "-P", "-F",
			"#{pane_id}\t#{pane_pid}", filepath.Join(dir, "codex"), "prompt")
		if i == 0 {
			t.Cleanup(func() { tmux("kill-server") })
		}
		pane, _, _ := strings.Cut(agent, "\t")
		tmux("select-pane", "-t", pane, "-T", tc.title)
		deadline := time.Now().Add(3 * time.Second)
		for strings.TrimSpace(tmux("capture-pane", "-p", "-t", pane)) != "ready" {
			if time.Now().After(deadline) {
				t.Fatalf("fake Codex in %s did not become ready", pane)
			}
			time.Sleep(10 * time.Millisecond)
		}
		rows = append(rows, agent+"\tcodex\t"+tc.status+"\t\t"+session+":0.0\t/")
	}

	out, err := exec.Command(pickerBinary, "list", "-provider", "codex").CombinedOutput()
	if err != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	slices.Sort(got)
	slices.Sort(rows)
	if !slices.Equal(got, rows) {
		t.Fatalf("got %q, want %q", got, rows)
	}
}
