package runnerv1

import (
	"fmt"
	"strings"
)

// Isolation is how strongly a runner keeps a run from the machine it runs on
// and from other runs. The levels are ordered, so a runner whose level is at
// least the one a pipeline needs can run it. The zero value is IsolationNone.
type Isolation int

const (
	// IsolationNone runs steps as plain processes of the runner's user.
	IsolationNone Isolation = iota
	// IsolationProcess confines each step's processes, as Seatbelt on macOS
	// and bubblewrap on Linux do.
	IsolationProcess
	// IsolationContainer runs each run in its own container on a shared kernel.
	IsolationContainer
	// IsolationGVisor runs each run in a container under gVisor, whose own
	// kernel stands between the run and the host's.
	IsolationGVisor
	// IsolationMicroVM runs each run in its own virtual machine.
	IsolationMicroVM
)

// isolationNames names each level, weakest first, as YAML and the wire write it.
var isolationNames = [...]string{
	IsolationNone:      "none",
	IsolationProcess:   "process",
	IsolationContainer: "container",
	IsolationGVisor:    "gvisor",
	IsolationMicroVM:   "microvm",
}

// ParseIsolation reads a level by its name. A name that is not a level is an
// error that lists the levels, and returns IsolationNone.
func ParseIsolation(name string) (Isolation, error) {
	for level, known := range isolationNames {
		if name == known {
			return Isolation(level), nil
		}
	}
	return IsolationNone, fmt.Errorf("isolation %q is not one of %s", name, strings.Join(isolationNames[:], ", "))
}

// Covers reports whether this level isolates a run at least as strongly as
// need. If it does, a runner that gives this level may take a run that needs
// need.
func (have Isolation) Covers(need Isolation) bool { return have >= need }

func (i Isolation) String() string {
	if i < 0 || int(i) >= len(isolationNames) {
		return fmt.Sprintf("isolation(%d)", int(i))
	}
	return isolationNames[i]
}

func (i Isolation) MarshalText() ([]byte, error) {
	if i < 0 || int(i) >= len(isolationNames) {
		return nil, fmt.Errorf("%s is not a level", i)
	}
	return []byte(isolationNames[i]), nil
}

// UnmarshalText reads a level from the wire. A name this side does not know
// reads as IsolationNone, so a runner is never trusted with more isolation
// than both sides understand.
func (i *Isolation) UnmarshalText(text []byte) error {
	*i, _ = ParseIsolation(string(text))
	return nil
}
