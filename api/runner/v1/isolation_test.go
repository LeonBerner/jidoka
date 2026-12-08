package runnerv1

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseIsolationReadsEveryLevel(t *testing.T) {
	for name, want := range map[string]Isolation{
		"none":      IsolationNone,
		"process":   IsolationProcess,
		"container": IsolationContainer,
		"gvisor":    IsolationGVisor,
		"microvm":   IsolationMicroVM,
	} {
		got, err := ParseIsolation(name)
		if err != nil || got != want {
			t.Errorf("ParseIsolation(%q) = %v, %v; want %v", name, got, err, want)
		}
		if got.String() != name {
			t.Errorf("%v.String() = %q, want %q", got, got.String(), name)
		}
	}
}

func TestParseIsolationRefusesAnythingElseAndNamesTheLevels(t *testing.T) {
	for _, name := range []string{"", "gVisor", "vm", "firecracker"} {
		got, err := ParseIsolation(name)
		if err == nil {
			t.Errorf("ParseIsolation(%q) = %v, want an error", name, got)
			continue
		}
		if !strings.Contains(err.Error(), "none, process, container, gvisor, microvm") {
			t.Errorf("ParseIsolation(%q) error = %q, want it to list the levels", name, err)
		}
	}
}

func TestALevelCoversItselfAndEveryWeakerLevel(t *testing.T) {
	levels := []Isolation{IsolationNone, IsolationProcess, IsolationContainer, IsolationGVisor, IsolationMicroVM}
	for i, have := range levels {
		for j, need := range levels {
			if got, want := have.Covers(need), i >= j; got != want {
				t.Errorf("%v.Covers(%v) = %v, want %v", have, need, got, want)
			}
		}
	}
}

// A runner that says nothing about its isolation, or names a level this
// version does not know, is taken to isolate nothing.
func TestAnUnsaidOrUnknownLevelOnTheWireIsNone(t *testing.T) {
	type said struct {
		Isolation Isolation `json:"isolation"`
	}
	for body, want := range map[string]Isolation{
		`{}`:                       IsolationNone,
		`{"isolation":"titanium"}`: IsolationNone,
		`{"isolation":""}`:         IsolationNone,
		`{"isolation":"gvisor"}`:   IsolationGVisor,
	} {
		var got said
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("decode %s: %v", body, err)
		}
		if got.Isolation != want {
			t.Errorf("%s reads as %v, want %v", body, got.Isolation, want)
		}
	}
	if body, err := json.Marshal(said{IsolationProcess}); err != nil || string(body) != `{"isolation":"process"}` {
		t.Fatalf("process encodes as %s, %v", body, err)
	}
}
