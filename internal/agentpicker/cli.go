package agentpicker

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
)

// Exit statuses.
const (
	exitFailure = 1
	exitUsage   = 2
	// exitReported means that select failed and has already shown the error in
	// tmux. display-popup -E passes it on, so popup does not show it again.
	exitReported = 3
)

var providerUsage = strings.Join(append([]string{"all"}, providerNames()...), "|")

func (a *App) Main(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(a.Stderr, "agent-picker: missing command")
		a.printUsage()
		return exitUsage
	}

	command := args[0]
	switch command {
	case "terminate":
		return a.terminateCommand(ctx, args[1:])
	case "version":
		return a.versionCommand(args[1:])
	}
	if command != "popup" && command != "select" && command != "list" && command != "rows" {
		fmt.Fprintf(a.Stderr, "agent-picker: unknown command %q\n", command)
		a.printUsage()
		return exitUsage
	}

	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(a.Stderr)
	provider := flags.String("provider", "all", "provider to show ("+providerUsage+")")
	buffer := ""
	if command == "select" {
		flags.StringVar(&buffer, "buffer", "", "tmux `buffer` that holds the rows to show")
	}
	flags.Usage = func() { a.printCommandUsage(command, flags) }
	if err := flags.Parse(args[1:]); err != nil {
		// flag has already printed the error and the usage.
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	if !validProvider(*provider) {
		fmt.Fprintf(a.Stderr, "agent-picker %s: invalid provider %q (want %s)\n", command, *provider, providerUsage)
		flags.Usage()
		return exitUsage
	}

	positionals := flags.Args()
	switch command {
	case "popup":
		if len(positionals) > 1 {
			fmt.Fprintln(a.Stderr, "agent-picker popup: expected at most one TMUX_CLIENT")
			flags.Usage()
			return exitUsage
		}
		client := ""
		if len(positionals) == 1 {
			client = positionals[0]
		}
		return a.popupCommand(ctx, *provider, client)
	case "select":
		if len(positionals) != 0 {
			fmt.Fprintf(a.Stderr, "agent-picker select: unexpected argument %q\n", positionals[0])
			flags.Usage()
			return exitUsage
		}
		if buffer == "" {
			fmt.Fprintln(a.Stderr, "agent-picker select: -buffer is required")
			flags.Usage()
			return exitUsage
		}
		return a.selectCommand(ctx, *provider, buffer)
	case "list", "rows":
		if len(positionals) != 0 {
			fmt.Fprintf(a.Stderr, "agent-picker %s: unexpected argument %q\n", command, positionals[0])
			flags.Usage()
			return exitUsage
		}
		write := a.List
		if command == "rows" {
			write = a.PickerRows
		}
		if err := write(ctx, *provider); err != nil {
			message := failureMessage(ctx, err)
			fmt.Fprintln(a.Stderr, message)
			// fzf runs rows to reload, and closes once it is left with no
			// rows, so the error is also shown in tmux.
			if command == "rows" {
				_ = a.displayMessage(ctx, os.Getenv("AGENT_PICKER_CLIENT"), message)
			}
			return exitFailure
		}
		return 0
	}
	return 0
}

// popupCommand runs from a tmux key binding when given a client. run-shell
// drops stderr there, and on a nonzero status replaces the pane with an error,
// so a failure is shown as one tmux message instead. Finding no agents is shown
// in tmux even without a client, in place of the popup.
func (a *App) popupCommand(ctx context.Context, provider, client string) int {
	err := a.Popup(ctx, provider, client)
	var noAgents noAgentsError
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errReported):
		if client != "" {
			return 0
		}
		return exitFailure
	case errors.As(err, &noAgents):
		displayErr := a.displayMessage(ctx, client, noAgents.Error())
		if displayErr == nil {
			return 0
		}
		fmt.Fprintln(a.Stderr, noAgents.Error())
		fmt.Fprintln(a.Stderr, "agent-picker: "+displayErr.Error())
		return exitFailure
	}
	message := failureMessage(ctx, err)
	if client != "" {
		displayErr := a.displayMessage(ctx, client, message)
		if displayErr == nil {
			return 0
		}
		fmt.Fprintln(a.Stderr, message)
		fmt.Fprintln(a.Stderr, "agent-picker: "+displayErr.Error())
		return exitFailure
	}
	fmt.Fprintln(a.Stderr, message)
	return exitFailure
}

// selectCommand shows failures in tmux when it runs in the popup, which closes
// as soon as select exits.
func (a *App) selectCommand(ctx context.Context, provider, buffer string) int {
	err := a.Select(ctx, provider, buffer)
	if err == nil {
		return 0
	}
	message := failureMessage(ctx, err)
	if client, inPopup := pickerClient(); inPopup {
		displayErr := a.displayMessage(ctx, client, message)
		if displayErr == nil {
			return exitReported
		}
		fmt.Fprintln(a.Stderr, message)
		fmt.Fprintln(a.Stderr, "agent-picker: "+displayErr.Error())
		return exitFailure
	}
	fmt.Fprintln(a.Stderr, message)
	return exitFailure
}

func failureMessage(ctx context.Context, err error) string {
	if ctx.Err() != nil {
		return "agent-picker: interrupted"
	}
	return "agent-picker: " + err.Error()
}

func validProvider(provider string) bool {
	return provider == "all" || providerLabel(provider) != ""
}

func (a *App) printUsage() {
	fmt.Fprintln(a.Stderr, "Usage:")
	fmt.Fprintf(a.Stderr, "  agent-picker popup [-provider %s] [TMUX_CLIENT]\n", providerUsage)
	fmt.Fprintf(a.Stderr, "  agent-picker list [-provider %s]\n", providerUsage)
	fmt.Fprintln(a.Stderr, "  agent-picker version")
	fmt.Fprintln(a.Stderr, "Used by the picker itself:")
	fmt.Fprintf(a.Stderr, "  agent-picker select [-provider %s] -buffer BUFFER\n", providerUsage)
	fmt.Fprintf(a.Stderr, "  agent-picker rows [-provider %s]\n", providerUsage)
	fmt.Fprintln(a.Stderr, "  agent-picker terminate -provider PROVIDER -pane PANE -pid PID -identity IDENTITY")
}

func (a *App) printCommandUsage(command string, flags *flag.FlagSet) {
	switch command {
	case "popup":
		fmt.Fprintf(a.Stderr, "Usage: agent-picker popup [-provider %s] [TMUX_CLIENT]\n", providerUsage)
	case "select":
		fmt.Fprintf(a.Stderr, "Usage: agent-picker select [-provider %s] -buffer BUFFER\n", providerUsage)
	default:
		fmt.Fprintf(a.Stderr, "Usage: agent-picker %s [-provider %s]\n", command, providerUsage)
	}
	flags.PrintDefaults()
}
