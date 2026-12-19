package agentpicker

import (
	"context"
	"errors"
	"fmt"
)

// errReported means that the error has already been shown to the user.
var errReported = errors.New("error already shown")

func (a *App) Popup(ctx context.Context, provider, client string) error {
	if _, err := a.Runner.LookPath("tmux"); err != nil {
		return errors.New("tmux is required")
	}
	width, err := a.option(ctx, "@agent_popup_width", "90%")
	if err != nil {
		return err
	}
	height, err := a.option(ctx, "@agent_popup_height", "90%")
	if err != nil {
		return err
	}

	command := "AGENT_PICKER_CLIENT=" + shellQuote(client) + " " +
		shellQuote(a.Executable) + " select -provider " + shellQuote(provider)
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
