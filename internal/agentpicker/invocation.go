package agentpicker

import (
	"path/filepath"
	"slices"
	"strings"
)

// interactiveProcess reports whether the arguments of p start an interactive
// agent. It does not check that p runs the provider's command.
func (a *App) interactiveProcess(p process, rules invocationRules) bool {
	args, err := a.Runner.ProcessArgs(p.pid)
	return err == nil && interactiveInvocation(rules, args)
}

// invocationRules describe a provider's command line well enough to tell an
// interactive agent from a one-shot or informational run.
type invocationRules struct {
	// valueFlags take the next argument as their value, unless written as
	// --flag=value or, for short flags, -fvalue.
	valueFlags []string
	// optionalValueFlags take the next argument as their value only when it
	// does not look like a flag. Without one, they open an interactive picker.
	optionalValueFlags []string
	// noninteractiveFlags mark a run that does not start an interactive agent.
	noninteractiveFlags []string
	// noninteractiveModes are subcommands that do not start an interactive agent.
	noninteractiveModes []string
	// shortPrint means that a short flag cluster containing p, such as -p or
	// -fp, requests print mode.
	shortPrint bool
	// scriptAfterExecutable means that an absolute .js path right after the
	// executable is the provider's script, not a prompt.
	scriptAfterExecutable bool
}

var (
	commonValueFlags          = []string{"-m", "--model", "--cwd", "--workspace", "--output-format", "--input-format"}
	commonNoninteractiveFlags = []string{"--help", "-h", "--version", "-V", "--list-models"}
	printFlags                = []string{"-v", "--print", "--bg", "--background", "--exec"}
)

// interactiveInvocation reports whether argv starts an interactive agent.
// Arguments come from the OS with their original boundaries, never shell words
// or ps's flattened command line. Only known noninteractive modes are excluded;
// a free-form positional prompt is valid for every provider.
func interactiveInvocation(rules invocationRules, argv []string) bool {
	if len(argv) == 0 || argv[0] == "" {
		return false
	}
	args := argv[1:]
	if len(args) > 0 && (filepath.Base(argv[0]) == "node" || (rules.scriptAfterExecutable && filepath.IsAbs(args[0]))) {
		switch filepath.Ext(args[0]) {
		case ".js", ".cjs", ".mjs":
			args = args[1:]
		}
	}
	mode := ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		flag, _, inlineValue := strings.Cut(arg, "=")
		short := len(arg) > 1 && arg[0] == '-' && arg[1] != '-'
		switch {
		case slices.Contains(rules.optionalValueFlags, flag):
			if !inlineValue && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
			}
		case slices.Contains(rules.noninteractiveFlags, flag):
			return false
		case slices.Contains(rules.valueFlags, flag):
			if !inlineValue {
				i++
				if i >= len(args) {
					return false
				}
			}
		case short && len(arg) > 2 && slices.Contains(rules.valueFlags, arg[:2]):
			// A short flag with an attached value, such as -mopus.
		case rules.shortPrint && short && strings.Contains(arg[1:], "p"):
			return false
		case (flag == "--type" && inlineValue) || arg == "--worker":
			// Node and Electron helper processes.
			return false
		case mode == "" && !strings.HasPrefix(arg, "-"):
			mode = arg
		}
	}
	return !slices.Contains(rules.noninteractiveModes, mode)
}
