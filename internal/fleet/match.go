package fleet

import (
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// OnlineWindow is the longest time since a runner's last contact for it to
// count as online. Runners poll every few seconds and send a heartbeat every 30.
const OnlineWindow = 90 * time.Second

func Online(runners []Runner, now time.Time) []Runner {
	var online []Runner
	for _, runner := range runners {
		if now.Sub(runner.LastContact) < OnlineWindow {
			online = append(online, runner)
		}
	}
	return online
}

// Needs is what a run asks of a runner. It holds the harnesses its agents run,
// the host labels of its runs_on, and the least isolation its pipeline names.
// What a
// runner lacks of them is a Needs too, empty when it lacks nothing.
type Needs struct {
	Harnesses []string
	Labels    []string
	Isolation runnerv1.Isolation
}

func (n Needs) Count() int {
	count := len(n.Harnesses) + len(n.Labels)
	if n.Isolation != runnerv1.IsolationNone {
		count++
	}
	return count
}

// A runner that did not report its harnesses, such as a Kubernetes runner, may
// have any harness. It must still advertise every label and give enough
// isolation.
func (n Needs) LackedBy(runner Runner) Needs {
	var lacks Needs
	for _, label := range n.Labels {
		if !slices.Contains(runner.Labels, label) {
			lacks.Labels = append(lacks.Labels, label)
		}
	}
	if runner.Probed {
		for _, name := range n.Harnesses {
			if !slices.Contains(runner.Harnesses, name) {
				lacks.Harnesses = append(lacks.Harnesses, name)
			}
		}
	}
	if !runner.Isolation.Covers(n.Isolation) {
		lacks.Isolation = n.Isolation
	}
	return lacks
}

// String names what n holds for a sentence: "harness codex, label gpu and at
// least gvisor isolation".
func (n Needs) String() string {
	var parts []string
	if len(n.Harnesses) > 0 {
		parts = append(parts, plural("harness", "harnesses", n.Harnesses))
	}
	if len(n.Labels) > 0 {
		parts = append(parts, plural("label", "labels", n.Labels))
	}
	if n.Isolation != runnerv1.IsolationNone {
		parts = append(parts, "at least "+n.Isolation.String()+" isolation")
	}
	return joined(parts)
}

func plural(one, many string, items []string) string {
	if len(items) == 1 {
		return one + " " + items[0]
	}
	return many + " " + joined(items)
}

func joined(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// Lacking is what the closest online runner lacks of want. The closest runner
// lacks the fewest things, and on a tie it is the one that lacks fewer labels.
// It
// is empty when an online runner has everything, or when no runner is online.
func Lacking(online []Runner, want Needs) Needs {
	var fewest Needs
	best := -1
	for _, runner := range online {
		lacks := want.LackedBy(runner)
		total := lacks.Count()
		if total == 0 {
			return Needs{}
		}
		if best < 0 || total < best || (total == best && len(lacks.Labels) < len(fewest.Labels)) {
			best, fewest = total, lacks
		}
	}
	return fewest
}
