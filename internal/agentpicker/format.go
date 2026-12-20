package agentpicker

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// listRows formats agents for the public list command: tab-separated, one
// agent per line, no header and no padding. The fields are the pane ID, PID,
// provider, status, last activity in Unix seconds (empty if unknown), tmux
// location and working directory. New fields are only ever added at the end.
func listRows(agents []Agent) string {
	var rows strings.Builder
	for _, agent := range agents {
		activity := ""
		if !agent.Activity.IsZero() {
			activity = strconv.FormatInt(agent.Activity.Unix(), 10)
		}
		fmt.Fprintf(&rows, "%s\t%d\t%s\t%s\t%s\t%s\t%s\n",
			agent.Pane, agent.PID, agent.Provider, agent.Status, activity, agent.Location, agent.Path)
	}
	return rows.String()
}

// Picker rows start with the fields that the picker's actions read, followed
// by the fields fzf shows, which are padded into columns and colored.
const (
	pickerPaneField     = "{1}"
	pickerPIDField      = "{2}"
	pickerProviderField = "{3}"
	pickerIdentityField = "{4}"
	pickerShownFields   = "5.."
	pickerDataFields    = 4
)

// pickerRows formats agents for fzf, which runs with --ansi.
func pickerRows(agents []Agent, now time.Time, home string) string {
	paths := make([]string, len(agents))
	locationWidth, pathWidth := 0, 0
	for i, agent := range agents {
		paths[i] = shortenHome(agent.Path, home)
		locationWidth = max(locationWidth, utf8.RuneCountInString(agent.Location))
		pathWidth = max(pathWidth, utf8.RuneCountInString(paths[i]))
	}
	providerWidth := providerColumnWidth()
	var rows strings.Builder
	for i, agent := range agents {
		age := "-"
		if !agent.Activity.IsZero() {
			age = strconv.Itoa(ageMinutes(now, agent.Activity)) + "m"
		}
		status := agent.Status.String()
		fmt.Fprintf(&rows, "%s\t%d\t%s\t%s\t%s\t%s\t\x1b[%sm%s\x1b[0m%s\t%5s\t%s\t%s\n",
			agent.Pane, agent.PID, agent.Provider, agent.Identity,
			agent.Pane, pad(agent.Provider, providerWidth),
			statusColor(agent.Status), status, strings.Repeat(" ", statusWidth-len(status)), age,
			pad(agent.Location, locationWidth), pad(paths[i], pathWidth))
	}
	return rows.String()
}

// statusWidth fits the longest status word.
const statusWidth = len("unknown")

// providerColumnWidth fits every provider's name, not only those listed, so that
// the columns stay in place when a reload changes which providers have agents.
func providerColumnWidth() int {
	width := 0
	for _, name := range providerNames() {
		width = max(width, utf8.RuneCountInString(name))
	}
	return width
}

// statusColor returns the ANSI SGR color of a status in the picker.
func statusColor(status Status) string {
	switch status {
	case StatusWaiting:
		return "33" // yellow
	case StatusIdle:
		return "32" // green
	case StatusWorking:
		return "31" // red
	}
	return "90" // gray
}

// pad pads value with spaces to width runes.
func pad(value string, width int) string {
	return value + strings.Repeat(" ", max(0, width-utf8.RuneCountInString(value)))
}

func shortenHome(path, home string) string {
	if home != "" && (path == home || strings.HasPrefix(path, home+"/")) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}
