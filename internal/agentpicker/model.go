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
	Activity time.Time
	Location string
	Path     string
}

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

func FormatRows(agents []Agent, now time.Time) []string {
	locationWidth, pathWidth := 0, 0
	for _, agent := range agents {
		locationWidth = max(locationWidth, utf8.RuneCountInString(agent.Location))
		pathWidth = max(pathWidth, utf8.RuneCountInString(agent.Path))
	}

	rows := make([]string, 0, len(agents))
	for _, agent := range agents {
		rows = append(rows, formatRow(agent, now, locationWidth, pathWidth))
	}
	return rows
}

func FormatRow(agent Agent, now time.Time) string {
	return formatRow(agent, now, utf8.RuneCountInString(agent.Location), utf8.RuneCountInString(agent.Path))
}

func formatRow(agent Agent, now time.Time, locationWidth, pathWidth int) string {
	ageNumber := ageMinutes(now, agent.Activity)
	age := "-"
	if !agent.Activity.IsZero() {
		age = strconv.Itoa(ageNumber) + "m"
	}
	return fmt.Sprintf("%s\t%d\t%-6s\t%5s\t%-*s\t%-*s\t%d",
		agent.Pane, agent.PID, agent.Provider, age,
		locationWidth, agent.Location, pathWidth, agent.Path, ageNumber)
}

func trimLine(value string) string { return strings.TrimRight(value, "\r\n") }

func shortenHome(path, home string) string {
	if home != "" && (path == home || strings.HasPrefix(path, home+"/")) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}
