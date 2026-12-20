package agentpicker

import (
	"context"
	"time"
)

// Agents put their terminal in raw mode. One that dies from SIGTERM without
// handling it, as Codex does, leaves the shell with no newline translation and
// maybe a hidden cursor. The modes have to be reset before the signal: shells
// such as zsh save the modes they find when a job ends, and bring them back
// after every command.

// Each script takes the terminal's path as $1. Redirecting stdin avoids the
// option that names a terminal, which differs between macOS and Linux.
const (
	// resetModesScript prints the current modes, then undoes raw mode. It leaves
	// out ixon, since many people turn it off to free ctrl-s.
	resetModesScript = `exec <"$1" && stty -g && stty brkint icrnl opost onlcr isig icanon iexten echo`
	// restoreModesScript takes the modes that resetModesScript printed as $2.
	restoreModesScript = `exec <"$1" && stty "$2"`
	showCursorScript   = `printf '\033[?25h' >"$1"`
)

// resetModes makes a terminal usable by a shell, and returns its previous modes,
// or "" if they are unknown. Failing to is no reason to keep an agent running.
func (a *App) resetModes(ctx context.Context, tty string) string {
	// The modes are printed before they change, so they are valid even if the
	// script then fails.
	out, _ := a.terminalScript(ctx, resetModesScript, tty)
	return trimLine(out)
}

// restoreModes gives an agent that is still running its modes back.
func (a *App) restoreModes(ctx context.Context, tty, modes string) {
	if modes != "" {
		_, _ = a.terminalScript(ctx, restoreModesScript, tty, modes)
	}
}

func (a *App) showCursor(ctx context.Context, tty string) {
	_, _ = a.terminalScript(ctx, showCursorScript, tty)
}

// terminalScript still runs briefly after ctx is cancelled, so that a terminal
// is not left half changed.
func (a *App) terminalScript(ctx context.Context, script, tty string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	return a.run(ctx, "sh", append([]string{"-c", script, "sh", "/dev/" + tty}, args...)...)
}
