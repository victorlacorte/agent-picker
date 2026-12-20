package agentpicker

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// processTable reads the running processes. systemProcesses returns the one
// for this platform.
type processTable interface {
	// all returns at least every process that has a terminal, by PID.
	all(context.Context) (map[int]process, error)
	// one samples a single process. It reports false if the process is gone.
	one(context.Context, int) (process, bool, error)
}

// psProcesses reads processes with ps. It needs tpgid and lstart, which are
// not in POSIX but are supported on macOS and the BSDs.
type psProcesses struct{ runner Runner }

const processFormat = "pid=,ppid=,pgid=,tpgid=,tty=,stat=,lstart=,comm="

func (t psProcesses) all(ctx context.Context) (map[int]process, error) {
	out, err := t.ps(ctx, "-Ao", processFormat)
	if err != nil {
		return nil, err
	}
	return parseProcesses(out), nil
}

func (t psProcesses) one(ctx context.Context, pid int) (process, bool, error) {
	out, err := t.ps(ctx, "-p", strconv.Itoa(pid), "-o", processFormat)
	if err != nil {
		// ps exits 1 without output when no process matches.
		if code, ok := exitCode(err); ok && code == 1 && strings.TrimSpace(out) == "" {
			return process{}, false, nil
		}
		return process{}, false, err
	}
	p, ok := parseProcesses(out)[pid]
	return p, ok, nil
}

func (t psProcesses) ps(ctx context.Context, args ...string) (string, error) {
	return runCommand(ctx, t.runner, Command{Name: "ps", Args: args, Env: map[string]string{"LC_ALL": "C", "TZ": "UTC"}})
}

func parseProcesses(out string) map[int]process {
	processes := make(map[int]process)
	for line := range strings.SplitSeq(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 12 {
			continue
		}
		pid, e1 := strconv.Atoi(fields[0])
		ppid, e2 := strconv.Atoi(fields[1])
		pgid, e3 := strconv.Atoi(fields[2])
		tpgid, e4 := strconv.Atoi(fields[3])
		started, e5 := time.Parse("Mon Jan 2 15:04:05 2006", strings.Join(fields[6:11], " "))
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil {
			continue
		}
		// Keep embedded spaces in executable paths after the metadata columns.
		command := line
		for range 11 {
			command = strings.TrimLeftFunc(command, unicode.IsSpace)
			command = command[strings.IndexFunc(command, unicode.IsSpace):]
		}
		processes[pid] = process{pid: pid, ppid: ppid, pgid: pgid, tpgid: tpgid,
			tty: strings.TrimPrefix(fields[4], "/dev/"), state: fields[5],
			started: started, command: strings.TrimLeftFunc(command, unicode.IsSpace)}
	}
	return processes
}
