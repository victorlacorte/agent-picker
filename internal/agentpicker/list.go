package agentpicker

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

type agentSnapshot struct {
	agents []Agent
	now    time.Time
}

func (a *App) snapshot(ctx context.Context, provider string) (agentSnapshot, error) {
	now := a.Clock.Now()
	agents, err := a.collectAgents(ctx, provider)
	if err != nil {
		return agentSnapshot{}, err
	}
	SortAgents(agents, now)
	return agentSnapshot{agents: agents, now: now}, nil
}

func (a *App) Agents(ctx context.Context, provider string) ([]Agent, error) {
	snapshot, err := a.snapshot(ctx, provider)
	return snapshot.agents, err
}

// collectAgents fails if the processes or panes cannot be read, or a provider
// cannot be configured, rather than reporting that there are no agents.
func (a *App) collectAgents(ctx context.Context, name string) ([]Agent, error) {
	selected := providers
	if name != "all" {
		only, ok := providerFor(name)
		if !ok {
			return nil, nil
		}
		selected = []provider{only}
	}
	inventory := a.startInventory(ctx)
	results := make([][]Agent, len(selected))
	errs := make([]error, len(selected))
	var wg sync.WaitGroup
	for i, p := range selected {
		wg.Go(func() { results[i], errs[i] = p.collect(a, ctx, p, inventory) })
	}
	wg.Wait()
	if err := inventory.wait(); err != nil {
		return nil, err
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	var agents []Agent
	for i, result := range results {
		for j := range result {
			result[j].Provider = selected[i].name
		}
		agents = append(agents, result...)
	}
	return agents, nil
}

// List writes the agents in the public list format. It writes nothing when
// there are no agents, and fails if it cannot tell.
func (a *App) List(ctx context.Context, provider string) error {
	agents, err := a.Agents(ctx, provider)
	if err != nil {
		return err
	}
	_, err = io.WriteString(a.Stdout, listRows(agents))
	return err
}

// PickerRows writes the agents in the picker format, for fzf to reload.
func (a *App) PickerRows(ctx context.Context, provider string) error {
	snapshot, err := a.snapshot(ctx, provider)
	if err != nil {
		return err
	}
	_, err = io.WriteString(a.Stdout, pickerRows(snapshot.agents, snapshot.now, a.Home))
	return err
}

func noAgentsMessage(provider string) string {
	if label := providerLabel(provider); label != "" {
		return "agent-picker: no running " + label + " agents found"
	}
	return "agent-picker: no running agents found"
}
