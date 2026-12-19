package agentpicker

import (
	"errors"
	"flag"
	"fmt"
	"runtime/debug"
)

func (a *App) versionCommand(args []string) int {
	flags := flag.NewFlagSet("version", flag.ContinueOnError)
	flags.SetOutput(a.Stderr)
	flags.Usage = func() { fmt.Fprintln(a.Stderr, "Usage: agent-picker version") }
	if err := flags.Parse(args); err != nil {
		// flag has already printed the error and the usage.
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintf(a.Stderr, "agent-picker version: unexpected argument %q\n", flags.Arg(0))
		flags.Usage()
		return exitUsage
	}
	fmt.Fprintln(a.Stdout, "agent-picker "+version(debug.ReadBuildInfo()))
	return 0
}

// version is the module version that Go stamps into the binary: the tag for
// go install and release builds, and a pseudo-version for local builds.
func version(info *debug.BuildInfo, ok bool) string {
	if !ok || info.Main.Version == "" {
		return "unknown"
	}
	return info.Main.Version
}
