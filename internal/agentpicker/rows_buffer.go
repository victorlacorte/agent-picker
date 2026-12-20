package agentpicker

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// popup passes its rows to select in a named tmux buffer, because the tmux
// server starts select, so the two share no pipe. The rows cannot go on the
// command line, whose length tmux limits. A named buffer is never the one that
// tmux pastes by default.

// storeRows puts the picker rows in a new tmux buffer and returns its name.
func (a *App) storeRows(ctx context.Context, rows string) (string, error) {
	buffer := "agent-picker-" + strconv.Itoa(os.Getpid())
	_, err := runCommand(ctx, a.Runner, Command{
		Name: "tmux", Args: []string{"load-buffer", "-b", buffer, "-"}, Input: strings.NewReader(rows),
	})
	if err != nil {
		return "", fmt.Errorf("store picker rows: %w", err)
	}
	return buffer, nil
}

// takeRows reads the rows that storeRows left, and deletes the buffer.
func (a *App) takeRows(ctx context.Context, buffer string) (string, error) {
	rows, err := a.run(ctx, "tmux", "save-buffer", "-b", buffer, "-", ";", "delete-buffer", "-b", buffer)
	if err != nil {
		return "", fmt.Errorf("read picker rows: %w", err)
	}
	return rows, nil
}

// discardRows deletes the buffer in case select never took the rows, even after
// ctx is cancelled. It normally fails, because the buffer is already gone.
func (a *App) discardRows(ctx context.Context, buffer string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_, _ = a.run(ctx, "tmux", "delete-buffer", "-b", buffer)
}
