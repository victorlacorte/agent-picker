package agentpicker

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var cursorProvider = provider{
	name: "cursor", label: "Cursor",
	collect: (*App).collectCursorAgents, interactive: (*App).cursorProcess,
}

var cursorInvocation = invocationRules{
	valueFlags:          slices.Concat(commonValueFlags, []string{"--resume", "--api-key", "--mode", "--worktree"}),
	noninteractiveFlags: slices.Concat(commonNoninteractiveFlags, printFlags),
	noninteractiveModes: []string{
		"ls", "list", "login", "logout", "status", "update", "upgrade", "mcp", "models",
		"install-shell-integration", "uninstall", "help",
	},
	shortPrint:            true,
	scriptAfterExecutable: true,
}

// Cursor CLI processes are identified by their installation directory. Their
// launcher replaces argv[0] with the invoked path, so the reported command is
// usually a link such as ~/.local/bin/agent, and the bundled executable is a
// plain "node".
func (a *App) collectCursorAgents(ctx context.Context, inventory *discoveryInventory) ([]Agent, error) {
	processName, err := a.option(ctx, "@cursor_agent_process_name", "")
	if err != nil {
		return nil, err
	}
	automatic := processName == ""
	names := []string{processName}
	if processName == "" {
		names = []string{"cursor-agent", "agent"}
	}
	var installs []*cursorInstall
	for _, name := range names {
		installed, err := a.Runner.LookPath(name)
		if err != nil {
			continue
		}
		if resolved, err := a.FS.EvalSymlinks(installed); err == nil {
			installed = resolved
		}
		root := cursorInstallRoot(installed)
		if automatic && name == "agent" && root == "" {
			continue // Do not mistake an unrelated agent executable for Cursor.
		}
		installs = append(installs, &cursorInstall{
			fs:     a.FS,
			binary: installed,
			root:   root,
			launchers: map[string]bool{
				"agent": true, "cursor-agent": true, filepath.Base(name): true,
			},
			resolved: make(map[string]bool),
		})
	}
	if inventory.wait() != nil || len(installs) == 0 {
		return nil, nil
	}
	chatDir := filepath.Clean(cursorChatsDir(a.Home)) + string(filepath.Separator)
	return a.collectByCommand(ctx, inventory, commandDiscovery{
		matches: func(p process) bool {
			for _, cursor := range installs {
				if cursor.matches(p.command) {
					return true
				}
			}
			return false
		},
		interactive: (*App).cursorProcess,
		activityFile: func(path string) bool {
			return strings.HasPrefix(path, chatDir) &&
				(filepath.Base(path) == "store.db" || filepath.Base(path) == "store.db-wal")
		},
	}), nil
}

// cursorProcess reports whether p is an interactive Cursor agent.
func (a *App) cursorProcess(p process) bool {
	return a.interactiveProcess(p, cursorInvocation)
}

// cursorInstallRoot returns the directory holding every installed version, so
// that agents started before an upgrade still match.
func cursorInstallRoot(binary string) string {
	for dir := filepath.Dir(binary); dir != "/" && dir != "."; dir = filepath.Dir(dir) {
		if filepath.Base(dir) == "cursor-agent" {
			return dir + string(filepath.Separator)
		}
	}
	return ""
}

type cursorInstall struct {
	fs        FileSystem
	binary    string
	root      string
	launchers map[string]bool
	resolved  map[string]bool
}

func (c *cursorInstall) matches(command string) bool {
	if c.root != "" && strings.HasPrefix(command, c.root) {
		return c.launchers[filepath.Base(command)] || filepath.Base(command) == "node"
	}
	if !c.launchers[filepath.Base(command)] {
		return false
	}
	if inside, ok := c.resolved[command]; ok {
		return inside
	}
	real, err := c.fs.EvalSymlinks(command)
	inside := err == nil && real == c.binary
	c.resolved[command] = inside
	return inside
}

// The Cursor CLI keeps chat databases under its configuration directory.
func cursorChatsDir(home string) string {
	if dir := strings.TrimSpace(os.Getenv("CURSOR_CONFIG_DIR")); dir != "" {
		return filepath.Join(dir, "chats")
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "cursor", "chats")
	}
	return filepath.Join(home, ".cursor", "chats")
}
