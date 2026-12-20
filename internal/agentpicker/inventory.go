package agentpicker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

type pane struct {
	ID, Location, Path string
}

// discoveryInventory holds the processes and tmux panes that every provider
// matches against. It is read in the background while providers prepare.
type discoveryInventory struct {
	wg                  sync.WaitGroup
	processes           map[int]process
	panes               map[string]pane
	processErr, paneErr error
}

func (a *App) startInventory(ctx context.Context) *discoveryInventory {
	inventory := &discoveryInventory{}
	inventory.wg.Go(func() { inventory.processes, inventory.processErr = a.processInventory(ctx) })
	inventory.wg.Go(func() { inventory.panes, inventory.paneErr = a.panes(ctx) })
	return inventory
}

// wait blocks until the inventory is read, and reports whether that failed.
// Providers stop early on failure, and collectAgents reports the error once.
func (inventory *discoveryInventory) wait() error {
	inventory.wg.Wait()
	return errors.Join(inventory.processErr, inventory.paneErr)
}

// panes maps each tmux pane's TTY to the pane. The list-panes format is derived
// from craftzdog/tmux-claude-hatch. See THIRD_PARTY_NOTICES.md.
func (a *App) panes(ctx context.Context) (map[string]pane, error) {
	out, err := a.run(ctx, "tmux", "list-panes", "-a", "-F", "#{pane_tty}\t#{pane_id}\t#{session_name}\t#{session_name}:#{window_index}.#{pane_index}\t#{pane_current_path}")
	if err != nil {
		return nil, fmt.Errorf("list tmux panes: %w", err)
	}
	panes := make(map[string]pane)
	for line := range strings.SplitSeq(out, "\n") {
		fields := strings.SplitN(line, "\t", 5)
		if len(fields) < 5 {
			continue
		}
		tty := strings.TrimPrefix(fields[0], "/dev/")
		panes[tty] = pane{ID: fields[1], Location: fields[3], Path: fields[4]}
	}
	return panes, nil
}
