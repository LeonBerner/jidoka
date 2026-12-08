package controlplane

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
)

// protoEnum is what every generated enum type offers.
type protoEnum interface {
	~int32
	Descriptor() protoreflect.EnumDescriptor
	String() string
}

// A value the contract adds to an enum, without a name for it in the table that
// maps stored names to it, would be sent as the fallback: a state that is wrong
// and that no test sees. This fails when a table misses a value, and when a name
// does not go to its value and back.
func checkTable[E protoEnum, N ~string](t *testing.T, table names[N, E]) {
	t.Helper()
	var zero E
	descriptor := zero.Descriptor()
	t.Run(string(descriptor.Name()), func(t *testing.T) {
		listed := map[E]N{}
		stored := map[N]bool{}
		for _, entry := range table {
			if entry.value == 0 {
				t.Errorf("%q maps to the unspecified value, which is never sent", entry.name)
			}
			if previous, duplicate := listed[entry.value]; duplicate {
				t.Errorf("%s is the value of both %q and %q", entry.value, previous, entry.name)
			}
			if stored[entry.name] {
				t.Errorf("%q is in the table twice", entry.name)
			}
			listed[entry.value], stored[entry.name] = entry.name, true

			if got := table.value(entry.name, 0); got != entry.value {
				t.Errorf("value(%q) = %s, want %s", entry.name, got, entry.value)
			}
			if got, ok := table.name(entry.value); !ok || got != entry.name {
				t.Errorf("name(%s) = %q, %v, want %q", entry.value, got, ok, entry.name)
			}
		}
		values := descriptor.Values()
		for i := range values.Len() {
			value := E(values.Get(i).Number())
			if value == 0 {
				continue
			}
			if _, ok := table.name(value); !ok {
				t.Errorf("%s has no name in its table", value)
			}
		}
		if _, ok := table.name(0); ok {
			t.Error("the unspecified value has a name")
		}
		if got := table.value("a name nobody stores", 0); got != 0 {
			t.Errorf("an unknown name = %s, want the fallback", got)
		}
	})
}

func TestEveryEnumValueTheAPISendsHasANameInItsTable(t *testing.T) {
	checkTable[jidokav1.JobState](t, jobStates)
	checkTable[jidokav1.RunState](t, runStates)
	checkTable[jidokav1.StepState](t, stepStates)
	checkTable[jidokav1.GateDecision](t, gateDecisions)
	checkTable[jidokav1.PullRequestState](t, pullRequestStates)
	checkTable[jidokav1.MergeDecision](t, mergeDecisions)
	checkTable[jidokav1.MergeRisk](t, mergeRisks)
	checkTable[jidokav1.HistoryKind](t, historyKinds)
	checkTable[jidokav1.StepKind](t, stepKinds)
	checkTable[jidokav1.Isolation](t, isolations)
}

func TestStepStateOfAnUnlistedNameIsUnknownAndOfNoNameIsUnspecified(t *testing.T) {
	if got := stepState(""); got != jidokav1.StepState_STEP_STATE_UNSPECIFIED {
		t.Errorf("no name = %s", got)
	}
	if got := stepState("exploded"); got != jidokav1.StepState_STEP_STATE_UNKNOWN {
		t.Errorf("an unlisted name = %s", got)
	}
}
