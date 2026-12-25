package fleet

import (
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const OnlineWindow = 90 * time.Second

func (r Runner) Online(now time.Time) bool { return now.Sub(r.LastContact) < OnlineWindow }

func Online(runners []Runner, now time.Time) []Runner {
	var online []Runner
	for _, runner := range runners {
		if runner.Online(now) {
			online = append(online, runner)
		}
	}
	return online
}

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
