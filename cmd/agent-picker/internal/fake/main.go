// Command fake stands in for tmux, ps, lsof, fzf and the agent CLIs in the
// black-box tests. The tests symlink each tool name to it, and it behaves
// according to the name it was invoked as and AGENT_PICKER_TEST_* variables.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func main() {
	name, args := filepath.Base(os.Args[0]), os.Args[1:]
	if log := os.Getenv("AGENT_PICKER_TEST_LOG"); log != "" {
		file, _ := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if file != nil {
			_, _ = file.WriteString(strings.Join(args, " ") + "\n")
			_ = file.Close()
		}
	}
	joined := strings.Join(args, " ")
	switch name {
	case "tmux":
		if len(args) > 0 && args[0] == os.Getenv("AGENT_PICKER_TEST_TMUX_FAIL") {
			_, _ = os.Stderr.WriteString("fake tmux " + args[0] + " failed\n")
			os.Exit(1)
		}
		if len(args) > 0 && args[0] == "display-popup" {
			status, _ := strconv.Atoi(os.Getenv("AGENT_PICKER_TEST_POPUP_STATUS"))
			os.Exit(status)
		}
		switch joined {
		case "show-option -gqv @agent_popup_width":
			_, _ = os.Stdout.WriteString("77%")
		case "show-option -gqv @agent_popup_height":
			_, _ = os.Stdout.WriteString("66%")
		default:
			if len(args) > 0 && args[0] == "list-panes" {
				_, _ = os.Stdout.WriteString(os.Getenv("AGENT_PICKER_TEST_PANES"))
			}
		}
	case "ps":
		if strings.Contains(joined, "ppid=") {
			started := os.Getenv("AGENT_PICKER_TEST_STARTED")
			if started == "" {
				started = "Mon Jan 2 12:00:00 2006"
			}
			for _, item := range []struct{ key, tty, command string }{
				{"CLAUDE", "ttys001", "claude"}, {"CODEX", "ttys002", "codex"},
				{"CURSOR", "ttys003", os.Getenv("AGENT_PICKER_TEST_CURSOR_PROCESS")},
			} {
				pid := os.Getenv("AGENT_PICKER_TEST_" + item.key + "_PID")
				if pid != "" && running(pid) {
					fmt.Printf("%s 1 %s %s %s S %s %s\n", pid, pid, pid, item.tty, started, item.command)
				}
			}
		}
	case "lsof":
		_, _ = os.Stdout.WriteString(os.Getenv("AGENT_PICKER_TEST_LSOF"))
	case "jq":
		_, _ = os.Stderr.WriteString("jq must not be called\n")
		os.Exit(9)
	case "claude", "codex", "cursor-agent":
		if os.Getenv("AGENT_PICKER_TEST_AGENT") == "1" {
			time.Sleep(time.Hour)
		}
	}
}

// running reports whether a fixture process has not exited, so that the
// fake ps stops listing it once it is gone.
func running(pid string) bool {
	n, err := strconv.Atoi(pid)
	return err != nil || syscall.Kill(n, 0) != syscall.ESRCH
}
