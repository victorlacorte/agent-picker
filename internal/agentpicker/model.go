package agentpicker

import (
	"cmp"
	"slices"
	"strings"
	"time"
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

func trimLine(value string) string { return strings.TrimRight(value, "\r\n") }
