package agentpicker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var claudeProvider = provider{
	name: "claude", label: "Claude",
	collect: (*App).collectClaudeAgents, interactive: (*App).claudeProcess,
}

var claudeInvocation = invocationRules{
	valueFlags: slices.Concat(commonValueFlags, []string{
		"--permission-mode", "--allowedTools", "--allowed-tools", "--disallowedTools", "--disallowed-tools",
		"--add-dir", "--agent", "--agents", "--system-prompt", "--append-system-prompt", "--mcp-config",
		"--settings", "--setting-sources", "--session-id", "--effort", "--betas",
	}),
	optionalValueFlags:  []string{"--resume", "-r", "--worktree", "-w"},
	noninteractiveFlags: slices.Concat(commonNoninteractiveFlags, printFlags),
	noninteractiveModes: []string{
		"agents", "auth", "config", "doctor", "install", "mcp", "plugin", "plugins", "setup-token",
		"update", "upgrade", "help",
	},
	shortPrint:            true,
	scriptAfterExecutable: true,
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

// The Claude provider retains behavior adapted from
// craftzdog/tmux-claude-session-manager. See THIRD_PARTY_NOTICES.md.
func (a *App) collectClaudeAgents(ctx context.Context, prov provider, inventory *discoveryInventory) ([]Agent, error) {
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
		return ok && record.modified.Unix() >= p.started.Unix() && prov.interactive(a, p)
	})
	var agents []Agent
	for tty, process := range leaders {
		record, pane := records[process.pid], inventory.panes[tty]
		activity := record.statusUpdated()
		if activity.IsZero() {
			activity = a.transcriptMTime(config, record.SessionID)
		}
		agents = append(agents, Agent{
			Pane: pane.ID, PID: process.pid, Identity: process.identity(),
			Status: record.status(), Activity: activity,
			Location: pane.Location, Path: record.CWD,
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

// claudeProcess reports whether p is an interactive Claude Code agent.
func (a *App) claudeProcess(p process) bool {
	args, err := a.Runner.ProcessArgs(p.pid)
	if err != nil {
		return false
	}
	base := filepath.Base(p.command)
	if base != "claude" {
		// npm Claude runs under Node. A generic Node process is not sufficient.
		if base != "node" || len(args) < 2 ||
			!strings.HasSuffix(filepath.ToSlash(args[1]), "/@anthropic-ai/claude-code/cli.js") {
			return false
		}
	}
	return interactiveInvocation(claudeInvocation, args)
}
