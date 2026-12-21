package agentpicker

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// provider is one agent CLI that the picker supports. Its code lives in its
// provider_NAME.go file, and adding it to providers is enough for the commands,
// usage text and picker to support it. Tests and the fake CLI in the black-box
// tests name the providers too.
type provider struct {
	// name identifies the provider in options and rows, and label in messages.
	name, label string
	// collect finds the provider's interactive agents. It prepares whatever does
	// not need the inventory before waiting for it, and returns no error when the
	// inventory failed. It leaves Agent.Provider for collectAgents to fill in.
	collect func(*App, context.Context, *discoveryInventory) ([]Agent, error)
}

// providers lists every provider, in the order that usage text shows them.
// Collectors may not refer to it or to their own provider value, which Go
// rejects as an initialization cycle. That is why collectAgents sets
// Agent.Provider.
var providers = []provider{claudeProvider, codexProvider, cursorProvider}

func providerNames() []string {
	names := make([]string, 0, len(providers))
	for _, provider := range providers {
		names = append(names, provider.name)
	}
	return names
}

func providerFor(name string) (provider, bool) {
	for _, provider := range providers {
		if provider.name == name {
			return provider, true
		}
	}
	return provider{}, false
}

func providerLabel(name string) string {
	provider, _ := providerFor(name)
	return provider.label
}

// commandDiscovery describes a provider whose agents are found by their command
// and whose last activity is the modification time of a file they keep open.
type commandDiscovery struct {
	// matches reports whether a process runs the provider's command at all.
	matches func(process) bool
	// interactive reports whether a matching process runs the provider
	// interactively.
	interactive func(*App, process) bool
	// tracksActivity reports whether the modification time of an open file
	// tells when the agent was last active.
	tracksActivity func(path string) bool
	// status reads an explicit status from the pane title, when supported.
	status func(title string) Status
}

// collectByCommand collects the agents of a provider that keeps no record of
// its running processes. The inventory must have been read.
func (a *App) collectByCommand(ctx context.Context, inventory *discoveryInventory, discovery commandDiscovery) []Agent {
	leaders, owners := foregroundAgents(inventory, discovery.matches)
	activity := a.openFileMTimes(ctx, owners, discovery.tracksActivity)
	agents := make([]Agent, 0, len(leaders))
	for _, tty := range slices.Sorted(maps.Keys(leaders)) {
		process, pane := leaders[tty], inventory.panes[tty]
		if !discovery.interactive(a, process) {
			continue
		}
		status := StatusUnknown
		if discovery.status != nil {
			status = discovery.status(pane.Title)
		}
		agents = append(agents, Agent{
			Pane: pane.ID, PID: process.pid,
			Status: status, Activity: activity[process.pid],
			Location: pane.Location, Path: pane.Path,
		})
	}
	return agents
}

// openFileMTimes finds the newest accepted file each agent has open. Activity
// is optional, so a missing or failing lsof only leaves it unknown. lsof also
// exits nonzero when one of the processes has exited, and keeps the rest.
func (a *App) openFileMTimes(ctx context.Context, owners map[int]int, accept func(string) bool) map[int]time.Time {
	activity := make(map[int]time.Time)
	if len(owners) == 0 {
		return activity
	}
	if _, err := a.Runner.LookPath("lsof"); err != nil {
		return activity
	}
	sortedPIDs := slices.Sorted(maps.Keys(owners))
	values := make([]string, len(sortedPIDs))
	for i, pid := range sortedPIDs {
		values[i] = strconv.Itoa(pid)
	}
	out, _ := a.run(ctx, "lsof", "-a", "-p", strings.Join(values, ","), "-Fn")

	currentPID := 0
	for line := range strings.SplitSeq(out, "\n") {
		if after, ok := strings.CutPrefix(line, "p"); ok {
			currentPID, _ = strconv.Atoi(after)
			continue
		}
		if currentPID == 0 || !strings.HasPrefix(line, "n") {
			continue
		}
		path := strings.TrimPrefix(line, "n")
		if !accept(path) {
			continue
		}
		info, err := a.FS.Stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		leaderPID, ok := owners[currentPID]
		if ok && info.ModTime().After(activity[leaderPID]) {
			activity[leaderPID] = info.ModTime()
		}
	}
	return activity
}
