package agentpicker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

type discoveryResult struct {
	empty bool
	err   error
}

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

// Select runs the picker. It returns nil when the user jumps to an agent,
// cancels, or there are no agents to pick from. It discovers agents itself,
// even after popup has, so that its rows are fresh.
func (a *App) Select(ctx context.Context, provider string) error {
	args, err := a.fzfArgs(ctx, provider)
	if err != nil {
		return err
	}

	// fzf starts while discovery runs. Discovery stops fzf if it fails or finds
	// no agents, and fzf exiting first stops discovery.
	discoveryCtx, cancelDiscovery := context.WithCancel(ctx)
	defer cancelDiscovery()
	reader, writer := io.Pipe()
	result := make(chan discoveryResult, 1)
	go func() {
		snapshot, err := a.snapshot(discoveryCtx, provider)
		switch {
		case discoveryCtx.Err() != nil:
			_ = writer.CloseWithError(discoveryCtx.Err())
			result <- discoveryResult{}
		case err != nil:
			_ = writer.CloseWithError(err)
			result <- discoveryResult{err: err}
			cancelDiscovery()
		case len(snapshot.agents) == 0:
			_ = writer.Close()
			result <- discoveryResult{empty: true}
			cancelDiscovery()
		default:
			_, writeErr := io.WriteString(writer, pickerRows(snapshot.agents, snapshot.now, a.Home))
			_ = writer.CloseWithError(writeErr)
			result <- discoveryResult{}
		}
	}()

	// Checked while discovery runs, so that it does not delay the picker.
	if a.fzfClosesWhenEmpty(discoveryCtx) {
		args = append([]string{closeWhenEmptyBinding}, args...)
	}
	selected, fzfErr := a.Runner.Run(discoveryCtx, Command{
		Name: "fzf", Args: args, Input: reader, Stderr: a.Stderr,
		Env: map[string]string{
			"FZF_DEFAULT_OPTS": "", "AGENT_PICKER": a.Executable,
			"AGENT_PICKER_PROVIDER": provider,
		},
	})
	cancelDiscovery()
	_ = reader.CloseWithError(context.Canceled)
	discovery := <-result
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case discovery.err != nil:
		return discovery.err
	case discovery.empty:
		return a.notify(ctx, noAgentsMessage(provider))
	case fzfErr != nil:
		// fzf exits 1 when nothing matches the query, and 130 when cancelled.
		if code, ok := exitCode(fzfErr); ok && (code == 1 || code == 130) {
			return nil
		}
		return fmt.Errorf("fzf failed: %w", fzfErr)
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

// notify tells the user something that is not an error. In the popup, which
// closes as soon as select exits, that takes a tmux message.
func (a *App) notify(ctx context.Context, message string) error {
	if client, inPopup := pickerClient(); inPopup {
		return a.displayMessage(ctx, client, message)
	}
	_, err := fmt.Fprintln(a.Stderr, message)
	return err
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
