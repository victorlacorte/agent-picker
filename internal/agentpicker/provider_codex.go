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
	collect: (*App).collectCodexAgents,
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
		interactive: (*App).codexProcess,
		status:      codexTitleStatus,
		matches:     func(p process) bool { return filepath.Base(p.command) == base },
		tracksActivity: func(path string) bool {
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

// codexTitleStatus reads Codex's activity and run-state title items. The
// default title can announce a request for input, but a spinner alone can
// also mean startup. Require an explicit app name and state for progress.
func codexTitleStatus(title string) Status {
	title = strings.TrimPrefix(title, "● ")
	first, _, _ := strings.Cut(title, " | ")
	if first == "[ ! ] Action Required" || first == "[ . ] Action Required" {
		return StatusWaiting
	}
	if frame, rest, ok := strings.Cut(title, " "); ok && slices.Contains([]string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}, frame) {
		title = rest
	}
	switch title {
	case "codex | Ready":
		return StatusIdle
	case "codex | Working", "codex | Thinking", "codex | Waiting":
		// Codex's Waiting run state refers to a background terminal.
		return StatusWorking
	}
	return StatusUnknown
}

// Some Codex versions keep a rollout file open under their home directory.
func codexSessionsDir(home string) string {
	base := os.Getenv("CODEX_HOME")
	if base == "" {
		base = filepath.Join(home, ".codex")
	}
	return filepath.Join(base, "sessions")
}
