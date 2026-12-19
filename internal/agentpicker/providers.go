package agentpicker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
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

// claudeRecord is one of the files Claude Code keeps in its sessions directory
// for each running process. The format is internal to Claude Code, so the
// status fields are read leniently: if they are missing or malformed, the
// status is unknown and the age comes from the transcript.
type claudeRecord struct {
	PID             int             `json:"pid"`
	SessionID       string          `json:"sessionId"`
	CWD             string          `json:"cwd"`
	Kind            string          `json:"kind"`
	Status          json.RawMessage `json:"status"`
	StatusUpdatedAt json.RawMessage `json:"statusUpdatedAt"`
	modified        time.Time
}

func (record claudeRecord) status() Status {
	var status string
	if json.Unmarshal(record.Status, &status) != nil {
		return StatusUnknown
	}
	switch status {
	case "waiting":
		return StatusWaiting
	case "idle":
		return StatusIdle
	case "busy":
		return StatusWorking
	}
	return StatusUnknown
}

// statusUpdated returns when the status last changed, or the zero time.
func (record claudeRecord) statusUpdated() time.Time {
	var milliseconds int64
	if json.Unmarshal(record.StatusUpdatedAt, &milliseconds) != nil || milliseconds <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(milliseconds)
}

// The Claude adapter retains behavior adapted from
// craftzdog/tmux-claude-session-manager. See THIRD_PARTY_NOTICES.md.
func (a *App) collectClaudeAgents(ctx context.Context, inventory *discoveryInventory) ([]Agent, error) {
	config := os.Getenv("CLAUDE_CONFIG_DIR")
	if config == "" {
		config = filepath.Join(a.Home, ".claude")
	}
	matches, err := a.FS.Glob(filepath.Join(config, "sessions", "*.json"))
	if err != nil {
		return nil, fmt.Errorf("find Claude agent records: %w", err)
	}
	records := make(map[int]claudeRecord)
	for _, match := range matches {
		// A record that cannot be read, such as one being removed as its agent
		// exits, only hides that agent.
		data, err := a.FS.ReadFile(match)
		if err != nil {
			continue
		}
		var record claudeRecord
		if json.Unmarshal(data, &record) != nil || record.Kind != "interactive" || record.SessionID == "" {
			continue
		}
		info, err := a.FS.Stat(match)
		if err != nil || info.IsDir() {
			continue
		}
		record.modified = info.ModTime()
		records[record.PID] = record
	}
	if inventory.wait() != nil {
		return nil, nil
	}
	leaders, _ := foregroundAgents(inventory, func(p process) bool {
		record, ok := records[p.pid]
		// A record older than this process belongs to an earlier use of the PID.
		return ok && record.modified.Unix() >= p.started.Unix() && a.claudeProcess(p)
	})
	var agents []Agent
	for tty, process := range leaders {
		record, pane := records[process.pid], inventory.panes[tty]
		activity := record.statusUpdated()
		if activity.IsZero() {
			activity = a.transcriptMTime(config, record.SessionID)
		}
		agents = append(agents, Agent{
			Provider: "claude", Pane: pane.ID, PID: process.pid, Identity: process.identity(),
			Status: record.status(), Activity: activity,
			Location: pane.Location, Path: shortenHome(record.CWD, a.Home),
		})
	}
	return agents, nil
}

func (a *App) transcriptMTime(config, sessionID string) time.Time {
	if sessionID == "" || strings.ContainsAny(sessionID, `/\*?[]`) {
		return time.Time{}
	}
	var newest time.Time
	matches, _ := a.FS.Glob(filepath.Join(config, "projects", "*", sessionID+".jsonl"))
	for _, match := range matches {
		info, err := a.FS.Stat(match)
		if err == nil && !info.IsDir() && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest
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
	leaders, owners := foregroundAgents(inventory, func(process process) bool {
		return filepath.Base(process.command) == base
	})
	ttys := slices.Sorted(maps.Keys(leaders))
	activity := a.openFileMTimes(ctx, owners, func(path string) bool {
		base := os.Getenv("CODEX_HOME")
		if base == "" {
			base = filepath.Join(a.Home, ".codex")
		}
		rolloutDir := filepath.Clean(filepath.Join(base, "sessions")) + string(filepath.Separator)
		name := filepath.Base(path)
		return strings.HasPrefix(path, rolloutDir) &&
			strings.HasPrefix(name, "rollout-") && filepath.Ext(name) == ".jsonl"
	})

	agents := make([]Agent, 0, len(ttys))
	for _, tty := range ttys {
		process, pane := leaders[tty], inventory.panes[tty]
		if !a.interactiveProcess(process, "codex") {
			continue
		}
		agents = append(agents, Agent{
			Provider: "codex", Pane: pane.ID, PID: process.pid, Identity: process.identity(),
			Activity: activity[process.pid],
			Location: pane.Location, Path: shortenHome(pane.Path, a.Home),
		})
	}
	return agents, nil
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
	leaders, owners := foregroundAgents(inventory, func(process process) bool {
		for _, cursor := range installs {
			if cursor.matches(process.command) {
				return true
			}
		}
		return false
	})
	ttys := slices.Sorted(maps.Keys(leaders))
	chatDir := filepath.Clean(cursorChatsDir(a.Home)) + string(filepath.Separator)
	activity := a.openFileMTimes(ctx, owners, func(path string) bool {
		return strings.HasPrefix(path, chatDir) &&
			(filepath.Base(path) == "store.db" || filepath.Base(path) == "store.db-wal")
	})

	agents := make([]Agent, 0, len(ttys))
	for _, tty := range ttys {
		process, pane := leaders[tty], inventory.panes[tty]
		if !a.interactiveProcess(process, "cursor") {
			continue
		}
		agents = append(agents, Agent{
			Provider: "cursor", Pane: pane.ID, PID: process.pid, Identity: process.identity(),
			Activity: activity[process.pid],
			Location: pane.Location, Path: shortenHome(pane.Path, a.Home),
		})
	}
	return agents, nil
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
