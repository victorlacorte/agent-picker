package agentpicker

import (
	"context"
	"errors"
	"fmt"
)

// errReported means that the error has already been shown to the user.
var errReported = errors.New("error already shown")

// noAgentsError means that there was nothing to pick from, so popup did not
// open. It is not a failure.
type noAgentsError struct {
	provider string
}

func (e noAgentsError) Error() string { return noAgentsMessage(e.provider) }

// Popup opens the picker in a tmux popup. It first checks everything that
// select would, so that the popup does not open only to close at once, and then
// passes select the rows it found.
func (a *App) Popup(ctx context.Context, provider, client string) error {
	if _, err := a.fzfArgs(ctx, provider); err != nil {
		return err
	}
	width, err := a.option(ctx, "@agent_popup_width", "90%")
	if err != nil {
		return err
	}
	height, err := a.option(ctx, "@agent_popup_height", "90%")
	if err != nil {
		return err
	}
	snapshot, err := a.snapshot(ctx, provider)
	if err != nil {
		return err
	}
	if len(snapshot.agents) == 0 {
		return noAgentsError{provider: provider}
	}

	buffer, err := a.storeRows(ctx, pickerRows(snapshot.agents, snapshot.now, a.Home))
	if err != nil {
		return err
	}
	// display-popup returns once the popup has closed.
	defer a.discardRows(ctx, buffer)

	command := "AGENT_PICKER_CLIENT=" + shellQuote(client) + " " +
		shellQuote(a.Executable) + " select -provider " + shellQuote(provider) + " -buffer " + shellQuote(buffer)
	args := []string{"display-popup"}
	if client != "" {
		args = append(args, "-c", client)
	}
	args = append(args, "-w", width, "-h", height, "-E", command)
	if _, err := a.run(ctx, "tmux", args...); err != nil {
		// display-popup -E exits with the status of select.
		if code, ok := exitCode(err); ok && code == exitReported {
			return errReported
		}
		return fmt.Errorf("open popup: %w", err)
	}
	return nil
}
