package agentpicker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

type pane struct {
	ID, Title, Location, Path string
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

func (a *App) panes(ctx context.Context) (map[string]pane, error) {
	// Strip field and record separators from application-controlled titles.
	const format = "#{pane_tty}\t#{pane_id}\t#{s/[\t\r\n]/ /:pane_title}\t" +
		"#{session_name}:#{window_index}.#{pane_index}\t#{pane_current_path}"
	out, err := a.run(ctx, "tmux", "list-panes", "-a", "-F", format)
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
		panes[tty] = pane{ID: fields[1], Title: fields[2], Location: fields[3], Path: fields[4]}
	}
	return panes, nil
}
