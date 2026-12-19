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

type providerAdapter struct {
	name    string
	label   string
	collect func(*App, context.Context, *discoveryInventory) ([]Agent, error)
}

var providerAdapters = []providerAdapter{
	{name: "claude", label: "Claude", collect: (*App).collectClaudeAgents},
	{name: "codex", label: "Codex", collect: (*App).collectCodexAgents},
	{name: "cursor", label: "Cursor", collect: (*App).collectCursorAgents},
}

func providerNames() []string {
	names := make([]string, 0, len(providerAdapters))
	for _, adapter := range providerAdapters {
		names = append(names, adapter.name)
	}
	return names
}

func providerAdapterFor(name string) (providerAdapter, bool) {
	for _, adapter := range providerAdapters {
		if adapter.name == name {
			return adapter, true
		}
	}
	return providerAdapter{}, false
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
func (a *App) collectAgents(ctx context.Context, provider string) ([]Agent, error) {
	var adapters []providerAdapter
	switch provider {
	case "all":
		adapters = providerAdapters
	default:
		if adapter, ok := providerAdapterFor(provider); ok {
			adapters = []providerAdapter{adapter}
		}
	}
	if len(adapters) == 0 {
		return nil, nil
	}
	inventory := a.startInventory(ctx)
	results := make([][]Agent, len(adapters))
	errs := make([]error, len(adapters))
	var wg sync.WaitGroup
	for i, adapter := range adapters {
		wg.Go(func() { results[i], errs[i] = adapter.collect(a, ctx, inventory) })
	}
	wg.Wait()
	if err := inventory.wait(); err != nil {
		return nil, err
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	var agents []Agent
	for _, result := range results {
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

func providerLabel(provider string) string {
	if adapter, ok := providerAdapterFor(provider); ok {
		return adapter.label
	}
	return ""
}

func noAgentsMessage(provider string) string {
	if label := providerLabel(provider); label != "" {
		return "agent-picker: no running " + label + " agents found"
	}
	return "agent-picker: no running agents found"
}
