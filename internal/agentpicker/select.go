package agentpicker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// pickerClient returns the tmux client that opened the popup, and whether
// select runs inside one.
func pickerClient() (string, bool) {
	return os.LookupEnv("AGENT_PICKER_CLIENT")
}

// fzfArgs checks that the picker can start, and returns the fzf arguments.
func (a *App) fzfArgs(ctx context.Context, provider string) ([]string, error) {
	for _, tool := range []string{"tmux", "fzf"} {
		if _, err := a.Runner.LookPath(tool); err != nil {
			return nil, errors.New(tool + " is required")
		}
	}
	options, err := a.option(ctx, "@agent_fzf_options", "")
	if err != nil {
		return nil, err
	}
	extra, err := SplitShellWords(options)
	if err != nil {
		return nil, fmt.Errorf("invalid fzf options: %w", err)
	}
	header := "Agents: enter jump, ctrl-x terminate"
	if label := providerLabel(provider); label != "" {
		header = label + " agents: enter jump, ctrl-x terminate"
	}
	args := []string{
		"--delimiter=\\t", "--with-nth=" + pickerShownFields, "--ansi", "--reverse", "--cycle",
		"--header=" + header,
		"--preview=tmux capture-pane -ept " + pickerPaneField, "--preview-window=up,70%,follow",
		`--bind=ctrl-x:execute-silent("$AGENT_PICKER" terminate -provider ` + pickerProviderField +
			` -pane ` + pickerPaneField + ` -pid ` + pickerPIDField + ` -identity ` + pickerIdentityField +
			`)+reload("$AGENT_PICKER" rows -provider "$AGENT_PICKER_PROVIDER")`,
	}
	return append(args, extra...), nil
}

// Select runs the picker on the rows that popup left in a tmux buffer. It
// returns nil when the user jumps to an agent or cancels. The rows are complete
// before fzf starts, so that the picker does not first appear empty.
func (a *App) Select(ctx context.Context, provider, buffer string) error {
	args, err := a.fzfArgs(ctx, provider)
	if err != nil {
		return err
	}
	rows, err := a.takeRows(ctx, buffer)
	if err != nil {
		return err
	}
	if a.fzfClosesWhenEmpty(ctx) {
		args = append([]string{closeWhenEmptyBinding}, args...)
	}
	selected, err := a.Runner.Run(ctx, Command{
		Name: "fzf", Args: args, Input: strings.NewReader(rows), Stderr: a.Stderr,
		Env: map[string]string{
			"FZF_DEFAULT_OPTS": "", "AGENT_PICKER": a.Executable,
			"AGENT_PICKER_PROVIDER": provider,
		},
	})
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		// fzf exits 1 when nothing matches the query, and 130 when cancelled.
		if code, ok := exitCode(err); ok && (code == 1 || code == 130) {
			return nil
		}
		return fmt.Errorf("fzf failed: %w", err)
	}

	selected = trimLine(selected)
	if selected == "" {
		return nil
	}
	fields := strings.Split(selected, "\t")
	if len(fields) < pickerDataFields {
		return fmt.Errorf("unexpected selection from fzf: %q", selected)
	}
	if err := a.jump(ctx, fields[0]); err != nil {
		return fmt.Errorf("jump to pane %s: %w", fields[0], err)
	}
	return nil
}

// closeWhenEmptyBinding closes the picker once a reload, such as the one after
// terminating the last agent, leaves no agents. A query that matches nothing
// does not close it, since $FZF_TOTAL_COUNT counts every row.
const closeWhenEmptyBinding = `--bind=load:transform:[ "$FZF_TOTAL_COUNT" -eq 0 ] && echo abort`

// fzfClosesWhenEmpty reports whether fzf supports closeWhenEmptyBinding, which
// needs $FZF_TOTAL_COUNT from fzf 0.46. Older versions keep an empty picker.
func (a *App) fzfClosesWhenEmpty(ctx context.Context) bool {
	out, err := a.run(ctx, "fzf", "--version")
	return err == nil && versionAtLeast(out, 0, 46)
}

// versionAtLeast reads a version such as "0.75.0 (Homebrew)". It reports false
// if the version cannot be read.
func versionAtLeast(version string, major, minor int) bool {
	fields := strings.Fields(version)
	if len(fields) == 0 {
		return false
	}
	parts := strings.SplitN(fields[0], ".", 3)
	if len(parts) < 2 {
		return false
	}
	gotMajor, majorErr := strconv.Atoi(parts[0])
	gotMinor, minorErr := strconv.Atoi(parts[1])
	if majorErr != nil || minorErr != nil {
		return false
	}
	return gotMajor > major || gotMajor == major && gotMinor >= minor
}

func (a *App) jump(ctx context.Context, pane string) error {
	session, err := a.tmux(ctx, "display-message", "-p", "-t", pane, "#{session_name}")
	if err != nil {
		return err
	}
	switchArgs := []string{"switch-client"}
	if client, _ := pickerClient(); client != "" {
		switchArgs = append(switchArgs, "-c", client)
	}
	for _, args := range [][]string{
		append(switchArgs, "-t", session),
		{"select-window", "-t", pane},
		{"select-pane", "-t", pane},
	} {
		if _, err := a.run(ctx, "tmux", args...); err != nil {
			return err
		}
	}
	return nil
}

// displayMessage shows a message in tmux. It still tries briefly after ctx is
// cancelled, so that the user learns why the picker stopped.
func (a *App) displayMessage(ctx context.Context, client, message string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	args := []string{"display-message"}
	if client != "" {
		args = append(args, "-c", client)
	}
	args = append(args, message)
	if _, err := a.run(ctx, "tmux", args...); err != nil {
		return fmt.Errorf("show tmux message: %w", err)
	}
	return nil
}
