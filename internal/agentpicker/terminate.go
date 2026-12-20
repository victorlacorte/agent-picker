package agentpicker

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

func (a *App) terminateCommand(ctx context.Context, args []string) int {
	flags := flag.NewFlagSet("terminate", flag.ContinueOnError)
	flags.SetOutput(a.Stderr)
	provider := flags.String("provider", "", "provider of the selected process")
	pane := flags.String("pane", "", "tmux pane ID")
	pid := flags.Int("pid", 0, "selected PID")
	identity := flags.String("identity", "", "process identity from the picker rows")
	flags.Usage = func() {
		fmt.Fprintln(a.Stderr, "Usage: agent-picker terminate -provider PROVIDER -pane PANE -pid PID -identity IDENTITY")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	paneNumber, paneErr := strconv.Atoi(strings.TrimPrefix(*pane, "%"))
	decoded, identityErr := hex.DecodeString(*identity)
	if providerLabel(*provider) == "" || *pid <= 1 || !strings.HasPrefix(*pane, "%") || paneErr != nil || paneNumber < 0 ||
		identityErr != nil || len(decoded) != 32 || flags.NArg() != 0 {
		fmt.Fprintln(a.Stderr, "agent-picker terminate: provider, pane, positive PID, and process identity are required")
		flags.Usage()
		return exitUsage
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := a.terminate(ctx, *provider, *pane, *pid, *identity); err != nil {
		// fzf runs terminate silently, so the error is also shown in tmux.
		message := "agent-picker: " + err.Error()
		fmt.Fprintln(a.Stderr, message)
		_ = a.displayMessage(ctx, os.Getenv("AGENT_PICKER_CLIENT"), message)
		return exitFailure
	}
	return 0
}

func (a *App) terminate(ctx context.Context, provider, pane string, pid int, identity string) error {
	changed := errors.New("agent changed or is no longer in the foreground; reload the picker")
	if pid <= 1 || identity == "" || providerLabel(provider) == "" {
		return changed
	}
	// Re-run provider and pane validation, rather than trusting an old fzf row.
	agents, err := a.Agents(ctx, provider)
	if err != nil {
		return err
	}
	found := false
	for _, agent := range agents {
		if agent.PID == pid && agent.Pane == pane && agent.Identity == identity {
			found = true
			break
		}
	}
	if !found {
		return changed
	}
	// Sample again immediately before the signal to narrow the discovery race.
	p, ok, err := a.readProcess(ctx, pid)
	if err != nil {
		return err
	}
	if !ok || !p.foreground() || p.identity() != identity {
		return changed
	}
	if provider == "claude" {
		if !a.claudeProcess(p) {
			return changed
		}
	} else if !a.interactiveProcess(p, provider) {
		return changed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	tty := p.tty
	modes := a.resetModes(ctx, tty)
	// Resetting the modes took a moment, so check once more that this is still
	// the same foreground process. If not, the terminal is no longer the agent's
	// and its modes must not come back.
	p, ok, err = a.readProcess(ctx, pid)
	if err != nil {
		a.restoreModes(ctx, tty, modes)
		return err
	}
	if !ok || !p.foreground() || p.identity() != identity {
		return changed
	}
	if err := a.Runner.Terminate(pid); err != nil {
		a.restoreModes(ctx, tty, modes)
		return fmt.Errorf("could not terminate process: %w", err)
	}
	if err := a.waitForExit(ctx, pid, identity); err != nil {
		a.restoreModes(ctx, tty, modes)
		return err
	}
	a.showCursor(ctx, tty)
	return nil
}

// Exiting after SIGTERM.
const (
	exitTimeout      = 2 * time.Second
	exitPollInterval = 50 * time.Millisecond
)

// waitForExit waits for a signalled agent to exit, so that the picker reloads
// without it. An agent that ignores SIGTERM is left running, never killed.
func (a *App) waitForExit(ctx context.Context, pid int, identity string) error {
	deadline := a.Clock.Now().Add(exitTimeout)
	for {
		p, ok, err := a.readProcess(ctx, pid)
		if err != nil {
			return err
		}
		// A zombie has exited and only waits for its parent. A new identity
		// means that the PID was reused after the agent exited.
		if !ok || p.identity() != identity || strings.Contains(p.state, "Z") {
			return nil
		}
		if !a.Clock.Now().Before(deadline) {
			return fmt.Errorf("agent is still running %v after SIGTERM", exitTimeout)
		}
		if err := a.Clock.Sleep(ctx, exitPollInterval); err != nil {
			return err
		}
	}
}
