package agentpicker

import (
	"context"
	"fmt"
	"strings"
	"time"
)

type process struct {
	pid, ppid, pgid, tpgid int
	tty, state, command    string
	started                time.Time
}

func (p process) foreground() bool {
	return p.pid > 1 && p.pgid > 0 && p.pgid == p.tpgid &&
		p.tty != "??" && p.tty != "?" && p.tty != "" &&
		!strings.ContainsAny(p.state, "TtXZ") && !p.started.IsZero()
}

func (a *App) processInventory(ctx context.Context) (map[int]process, error) {
	processes, err := a.Processes.all(ctx)
	if err != nil {
		return nil, fmt.Errorf("list processes: %w", err)
	}
	return processes, nil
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
