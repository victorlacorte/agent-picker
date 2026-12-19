package agentpicker

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Agent struct {
	Provider string
	Pane     string
	PID      int
	Identity string
	Status   Status
	Activity time.Time
	Location string
	Path     string
}

// Status is what an agent reports about its own progress. The zero value is
// unknown, for providers that do not report it.
type Status int

const (
	StatusUnknown Status = iota
	StatusWaiting
	StatusIdle
	StatusWorking
)

func (s Status) String() string {
	switch s {
	case StatusWaiting:
		return "waiting"
	case StatusIdle:
		return "idle"
	case StatusWorking:
		return "working"
	}
	return "unknown"
}

// rank orders agents by how much they need the user: waiting first, working
// last.
func (s Status) rank() int {
	switch s {
	case StatusWaiting:
		return 0
	case StatusIdle:
		return 1
	case StatusWorking:
		return 3
	}
	return 2
}

// color is the ANSI SGR color of the status in the picker.
func (s Status) color() string {
	switch s {
	case StatusWaiting:
		return "33" // yellow
	case StatusIdle:
		return "32" // green
	case StatusWorking:
		return "31" // red
	}
	return "90" // gray
}

// statusWidth fits the longest status word.
const statusWidth = len("unknown")

func ageMinutes(now time.Time, activity time.Time) int {
	if activity.IsZero() {
		return 0
	}
	age := int(now.Sub(activity).Minutes())
	if age < 0 {
		return 0
	}
	return age
}

func SortAgents(agents []Agent, now time.Time) {
	slices.SortStableFunc(agents, func(a, b Agent) int {
		if order := cmp.Compare(a.Status.rank(), b.Status.rank()); order != 0 {
			return order
		}
		// Agents with a known activity time come before those without one.
		if aUnknown, bUnknown := a.Activity.IsZero(), b.Activity.IsZero(); aUnknown != bUnknown {
			if aUnknown {
				return 1
			}
			return -1
		}
		return cmp.Or(
			cmp.Compare(ageMinutes(now, a.Activity), ageMinutes(now, b.Activity)),
			strings.Compare(a.Pane, b.Pane),
			strings.Compare(a.Location, b.Location),
		)
	})
}

// FormatRows aligns the agents in columns. With color, the status is colored
// for the picker, which runs fzf with --ansi.
func FormatRows(agents []Agent, now time.Time, color bool) []string {
	locationWidth, pathWidth := 0, 0
	for _, agent := range agents {
		locationWidth = max(locationWidth, utf8.RuneCountInString(agent.Location))
		pathWidth = max(pathWidth, utf8.RuneCountInString(agent.Path))
	}

	rows := make([]string, 0, len(agents))
	for _, agent := range agents {
		rows = append(rows, formatRow(agent, now, color, locationWidth, pathWidth))
	}
	return rows
}

func formatRow(agent Agent, now time.Time, color bool, locationWidth, pathWidth int) string {
	ageNumber := ageMinutes(now, agent.Activity)
	age := "-"
	if !agent.Activity.IsZero() {
		age = strconv.Itoa(ageNumber) + "m"
	}
	status := agent.Status.String()
	padding := strings.Repeat(" ", statusWidth-len(status))
	if color {
		status = "\x1b[" + agent.Status.color() + "m" + status + "\x1b[0m"
	}
	return fmt.Sprintf("%s\t%d\t%-6s\t%s%s\t%5s\t%-*s\t%-*s\t%d",
		agent.Pane, agent.PID, agent.Provider, status, padding, age,
		locationWidth, agent.Location, pathWidth, agent.Path, ageNumber)
}

func trimLine(value string) string { return strings.TrimRight(value, "\r\n") }

func shortenHome(path, home string) string {
	if home != "" && (path == home || strings.HasPrefix(path, home+"/")) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}
