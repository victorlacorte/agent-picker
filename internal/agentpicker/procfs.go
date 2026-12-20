package agentpicker

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// procfsProcesses reads processes from Linux's /proc. Unlike ps, it does not
// depend on which ps is installed, gives the whole argv[0] rather than a name
// cut to 15 bytes, and gives start times in clock ticks rather than seconds.
//
// It is built on every platform so that its tests run on all of them.
type procfsProcesses struct{ root string }

// clockTicks is the number of clock ticks per second in /proc. The kernel
// reports them to programs at this fixed rate on every platform Go supports.
const clockTicks = 100

func (t procfsProcesses) all(ctx context.Context) (map[int]process, error) {
	boot, err := t.bootTime()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(t.root)
	if err != nil {
		return nil, err
	}
	processes := make(map[int]process)
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Processes come and go while they are read, and one that cannot be
		// read only hides itself.
		p, err := t.read(pid, boot)
		if err == nil && p.tty != noTTY {
			processes[pid] = p
		}
	}
	return processes, nil
}

func (t procfsProcesses) one(ctx context.Context, pid int) (process, bool, error) {
	if err := ctx.Err(); err != nil {
		return process{}, false, err
	}
	boot, err := t.bootTime()
	if err != nil {
		return process{}, false, err
	}
	p, err := t.read(pid, boot)
	// A process that exits while its files are read gives ESRCH.
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return process{}, false, nil
	}
	return p, err == nil, err
}

func (t procfsProcesses) read(pid int, boot time.Time) (process, error) {
	directory := filepath.Join(t.root, strconv.Itoa(pid))
	stat, err := os.ReadFile(filepath.Join(directory, "stat"))
	if err != nil {
		return process{}, err
	}
	p, err := parseProcStat(string(stat), boot)
	if err != nil {
		return process{}, err
	}
	cmdline, err := os.ReadFile(filepath.Join(directory, "cmdline"))
	if err != nil {
		return process{}, err
	}
	// Zombies and kernel threads have no arguments, and keep the short name.
	if command, _, _ := strings.Cut(string(cmdline), "\x00"); command != "" {
		p.command = command
	}
	return p, nil
}

// bootTime is what start times are relative to.
func (t procfsProcesses) bootTime() (time.Time, error) {
	path := filepath.Join(t.root, "stat")
	data, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}, err
	}
	for line := range strings.Lines(string(data)) {
		if value, ok := strings.CutPrefix(line, "btime "); ok {
			seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			if err != nil {
				return time.Time{}, fmt.Errorf("read boot time: %w", err)
			}
			return time.Unix(seconds, 0).UTC(), nil
		}
	}
	return time.Time{}, errors.New("no boot time in " + path)
}

// parseProcStat parses /proc/PID/stat, described in proc_pid_stat(5). The
// command is only the short name, which can itself hold spaces and
// parentheses, so the other fields are counted from the last parenthesis.
func parseProcStat(stat string, boot time.Time) (process, error) {
	invalid := errors.New("unexpected format of /proc/PID/stat")
	open, end := strings.IndexByte(stat, '('), strings.LastIndexByte(stat, ')')
	if open < 0 || end < open {
		return process{}, invalid
	}
	pid, err := strconv.Atoi(strings.TrimSpace(stat[:open]))
	if err != nil {
		return process{}, invalid
	}
	// fields[0] is field 3 in the manual.
	fields := strings.Fields(stat[end+1:])
	if len(fields) < 20 {
		return process{}, invalid
	}
	ppid, e1 := strconv.Atoi(fields[1])
	pgid, e2 := strconv.Atoi(fields[2])
	device, e3 := strconv.Atoi(fields[4])
	tpgid, e4 := strconv.Atoi(fields[5])
	ticks, e5 := strconv.ParseInt(fields[19], 10, 64)
	if errors.Join(e1, e2, e3, e4, e5) != nil {
		return process{}, invalid
	}
	return process{
		pid: pid, ppid: ppid, pgid: pgid, tpgid: tpgid,
		tty: ttyName(uint32(device)), state: fields[0], command: stat[open+1 : end],
		started:    boot.Add(time.Duration(ticks) * (time.Second / clockTicks)),
		startTicks: ticks,
	}, nil
}

// noTTY is the terminal of processes that have none, as ps prints it.
const noTTY = "?"

// ttyName names the pseudo-terminal with a device number from /proc/PID/stat,
// relative to /dev. Every tmux pane is one, so other terminals count as none.
func ttyName(device uint32) string {
	major := device >> 8 & 0xfff
	minor := device&0xff | device>>12&0xfff00
	if major < 136 || major > 143 {
		return noTTY
	}
	return "pts/" + strconv.Itoa(int((major-136)*256+minor))
}
