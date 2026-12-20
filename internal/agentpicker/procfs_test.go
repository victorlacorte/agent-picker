package agentpicker

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

// procFixture writes a /proc tree. Keys are paths relative to its root.
func procFixture(t *testing.T, files map[string]string) procfsProcesses {
	t.Helper()
	root := t.TempDir()
	for name, contents := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return procfsProcesses{root: root}
}

const pts3 = 136<<8 | 3

// procStat formats the fields of /proc/PID/stat that precede the start time,
// with the rest of the line that follows it.
func procStat(pid int, name, state string, ppid, pgid, tty, tpgid, ticks int) string {
	return fmt.Sprintf("%d (%s) %s %d %d %d %d %d 4194304 1 2 3 4 5 6 7 8 20 0 1 0 %d 999 88 77\n",
		pid, name, state, ppid, pgid, pgid, tty, tpgid, ticks)
}

func TestProcfsReadsProcesses(t *testing.T) {
	table := procFixture(t, map[string]string{
		"stat":      "cpu  1 2 3\nbtime 1000\nprocesses 9\n",
		"uptime":    "ignored",
		"1/stat":    procStat(1, "init", "S", 0, 1, 0, -1, 1),
		"1/cmdline": "/sbin/init\x00",
		// The short name is the script's interpreter, and argv[0] its launcher.
		"100/stat":    procStat(100, "odd) S (name", "S", 50, 100, pts3, 100, 250),
		"100/cmdline": "/home/me/.local/bin/agent\x00--flag\x00",
		"101/stat":    procStat(101, "defunct name", "Z", 100, 100, pts3, 100, 300),
		"101/cmdline": "",
		"102/stat":    "garbage",
		"102/cmdline": "x\x00",
		"103/cmdline": "no stat\x00",
	})
	agent := process{pid: 100, ppid: 50, pgid: 100, tpgid: 100, tty: "pts/3", state: "S",
		command: "/home/me/.local/bin/agent", started: time.Unix(1002, 500_000_000).UTC(), startTicks: 250}
	zombie := process{pid: 101, ppid: 100, pgid: 100, tpgid: 100, tty: "pts/3", state: "Z",
		command: "defunct name", started: time.Unix(1003, 0).UTC(), startTicks: 300}

	all, err := table.all(t.Context())
	if err != nil || !reflect.DeepEqual(all, map[int]process{100: agent, 101: zombie}) {
		t.Fatalf("all=%#v err=%v", all, err)
	}
	if !agent.foreground() || zombie.foreground() {
		t.Fatal("only the agent is in the foreground")
	}
	if p, ok, err := table.one(t.Context(), 100); err != nil || !ok || p != agent {
		t.Fatalf("one=%#v ok=%v err=%v", p, ok, err)
	}
	if p, ok, err := table.one(t.Context(), 1); err != nil || !ok || p.foreground() {
		t.Fatalf("process without a terminal: %#v ok=%v err=%v", p, ok, err)
	}
	if _, ok, err := table.one(t.Context(), 999); err != nil || ok {
		t.Fatalf("missing process: ok=%v err=%v", ok, err)
	}
	if _, ok, err := table.one(t.Context(), 102); err == nil || ok {
		t.Fatalf("malformed process: ok=%v err=%v", ok, err)
	}
}

func TestProcfsFailuresAreErrors(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"not mounted":  {},
		"no boot time": {"stat": "cpu 1\n"},
		"bad boot":     {"stat": "btime soon\n"},
	} {
		t.Run(name, func(t *testing.T) {
			table := procFixture(t, files)
			if _, err := table.all(t.Context()); err == nil {
				t.Fatal("all did not fail")
			}
			if _, _, err := table.one(t.Context(), 100); err == nil {
				t.Fatal("one did not fail")
			}
		})
	}
}

// The clock can be corrected while the picker is open, which moves the boot
// time. That must not look like another process, while a PID reused within the
// same second must.
func TestProcfsIdentityUsesTicks(t *testing.T) {
	stat := procStat(100, "codex", "S", 1, 100, pts3, 100, 250)
	parse := func(stat string, boot int64) process {
		p, err := parseProcStat(stat, time.Unix(boot, 0))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	original := parse(stat, 1000)
	if parse(stat, 1001).identity() != original.identity() {
		t.Fatal("a clock correction changed the identity")
	}
	if parse(procStat(100, "codex", "S", 1, 100, pts3, 100, 251), 1000).identity() == original.identity() {
		t.Fatal("a process started one tick later has the same identity")
	}
}

func TestTTYName(t *testing.T) {
	for device, want := range map[uint32]string{
		0:                       "?",
		4<<8 | 1:                "?", // /dev/tty1
		136 << 8:                "pts/0",
		136<<8 | 255:            "pts/255",
		137<<8 | 1:              "pts/257",
		136<<8 | 0x2c | 0x1<<20: "pts/300",
	} {
		if got := ttyName(device); got != want {
			t.Errorf("ttyName(%#x)=%q want %q", device, got, want)
		}
	}
}

// The table for this platform reads a real process: this one.
func TestSystemProcesses(t *testing.T) {
	p, ok, err := systemProcesses(OSRunner{}).one(t.Context(), os.Getpid())
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	age := time.Since(p.started)
	if p.pid != os.Getpid() || p.ppid != os.Getppid() || filepath.Base(p.command) != filepath.Base(os.Args[0]) ||
		p.state == "" || age < -2*time.Second || age > time.Hour {
		t.Fatalf("process=%#v age=%v", p, age)
	}
	if args, err := (OSRunner{}).ProcessArgs(p.pid); err != nil || !slices.Equal(args, os.Args) {
		t.Fatalf("args=%q err=%v", args, err)
	}
}
