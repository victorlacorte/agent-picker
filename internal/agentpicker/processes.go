package agentpicker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

type process struct {
	pid, ppid, pgid, tpgid int
	tty, state, command    string
	started                time.Time
	// startTicks is the exact start in clock ticks since boot, or 0 if only
	// started is known. Unlike started, it does not move with the system clock.
	startTicks int64
}

func (p process) foreground() bool {
	return p.pid > 1 && p.pgid > 0 && p.pgid == p.tpgid &&
		p.tty != "??" && p.tty != "?" && p.tty != "" &&
		!strings.ContainsAny(p.state, "TtXZ") && !p.started.IsZero()
}

func (p process) identity() string {
	if p.started.IsZero() {
		return ""
	}
	start := p.started.Unix()
	if p.startTicks != 0 {
		start = p.startTicks
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%d\x00%d\x00%d\x00%s\x00%s\x00%d",
		p.pid, p.ppid, p.pgid, p.tty, p.command, start))
	return hex.EncodeToString(sum[:])
}

func (a *App) processInventory(ctx context.Context) (map[int]process, error) {
	processes, err := a.Processes.all(ctx)
	if err != nil {
		return nil, fmt.Errorf("list processes: %w", err)
	}
	return processes, nil
}

// readProcess samples one process. It reports false if the process is gone.
func (a *App) readProcess(ctx context.Context, pid int) (process, bool, error) {
	p, ok, err := a.Processes.one(ctx, pid)
	if err != nil {
		return process{}, false, fmt.Errorf("inspect process %d: %w", pid, err)
	}
	return p, ok, nil
}

// foregroundAgents finds the agent in the foreground job of each pane tty. It
// returns the agent's root process per tty, and maps every process in the job
// that descends from a root, shell wrappers included, to that root's PID.
// Multiple independent matching roots in one job are ambiguous and omitted.
func foregroundAgents(inventory *discoveryInventory, matches func(process) bool) (map[string]process, map[int]int) {
	matched := make(map[int]process)
	for pid, p := range inventory.processes {
		if _, ok := inventory.panes[p.tty]; ok && p.foreground() && matches(p) {
			matched[pid] = p
		}
	}
	leaders := make(map[string]process)
	ambiguous := make(map[string]bool)
	for _, p := range matched {
		root := p
		ancestor := p
		for depth := 0; depth < len(inventory.processes); depth++ {
			parent, ok := inventory.processes[ancestor.ppid]
			if !ok || parent.tty != p.tty || parent.pgid != p.pgid || parent.pid == ancestor.pid {
				break
			}
			if _, ok := matched[parent.pid]; ok {
				root = parent
			}
			ancestor = parent
		}
		if prior, ok := leaders[p.tty]; ok && prior.pid != root.pid {
			ambiguous[p.tty] = true
		}
		leaders[p.tty] = root
	}
	for tty := range ambiguous {
		delete(leaders, tty)
	}
	owners := make(map[int]int)
	for pid, p := range inventory.processes {
		leader, ok := leaders[p.tty]
		if !ok || p.pgid != leader.pgid {
			continue
		}
		ancestor := p
		for depth := 0; depth < len(inventory.processes); depth++ {
			if ancestor.pid == leader.pid {
				owners[pid] = leader.pid
				break
			}
			parent, ok := inventory.processes[ancestor.ppid]
			if !ok || parent.tty != p.tty || parent.pgid != p.pgid || parent.pid == ancestor.pid {
				break
			}
			ancestor = parent
		}
	}
	return leaders, owners
}
