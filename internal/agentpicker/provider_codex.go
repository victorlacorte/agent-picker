package agentpicker

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var codexProvider = provider{
	name: "codex", label: "Codex",
	collect: (*App).collectCodexAgents, interactive: (*App).codexProcess,
}

var codexInvocation = invocationRules{
	valueFlags: slices.Concat(commonValueFlags, []string{
		"-c", "--config", "-p", "--profile", "-s", "--sandbox", "-a", "--ask-for-approval", "-C", "--cd",
		"--add-dir", "--enable", "--disable", "-i", "--image", "--local-provider",
	}),
	noninteractiveFlags: commonNoninteractiveFlags,
	noninteractiveModes: []string{
		"exec", "e", "review", "login", "logout", "mcp", "mcp-server", "app-server", "app", "completion",
		"sandbox", "debug", "apply", "a", "cloud", "features", "help",
	},
}

func (a *App) collectCodexAgents(ctx context.Context, inventory *discoveryInventory) ([]Agent, error) {
	processName, err := a.option(ctx, "@codex_agent_process_name", "codex")
	if err != nil {
		return nil, err
	}
	_, lookupErr := a.Runner.LookPath(processName)
	if inventory.wait() != nil || lookupErr != nil {
		return nil, nil
	}

	base := filepath.Base(processName)
	rolloutDir := codexSessionsDir(a.Home) + string(filepath.Separator)
	return a.collectByCommand(ctx, inventory, commandDiscovery{
		matches:     func(p process) bool { return filepath.Base(p.command) == base },
		interactive: (*App).codexProcess,
		activityFile: func(path string) bool {
			name := filepath.Base(path)
			return strings.HasPrefix(path, rolloutDir) &&
				strings.HasPrefix(name, "rollout-") && filepath.Ext(name) == ".jsonl"
		},
	}), nil
}

// codexProcess reports whether p is an interactive Codex agent.
func (a *App) codexProcess(p process) bool {
	return a.interactiveProcess(p, codexInvocation)
}

// Codex keeps a rollout file open for each session under its home directory.
func codexSessionsDir(home string) string {
	base := os.Getenv("CODEX_HOME")
	if base == "" {
		base = filepath.Join(home, ".codex")
	}
	return filepath.Join(base, "sessions")
}
