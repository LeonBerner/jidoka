package controlplane

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

type protoEnum interface {
	~int32
	Descriptor() protoreflect.EnumDescriptor
	String() string
}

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
	checkTable[tsunev1.JobState](t, jobStates)
	checkTable[tsunev1.JobGroup](t, jobGroups)
	checkTable[tsunev1.RunState](t, runStates)
	checkTable[tsunev1.StepState](t, stepStates)
	checkTable[tsunev1.GateDecision](t, gateDecisions)
	checkTable[tsunev1.PullRequestState](t, pullRequestStates)
	checkTable[tsunev1.MergeDecision](t, mergeDecisions)
	checkTable[tsunev1.MergeRisk](t, mergeRisks)
	checkTable[tsunev1.HistoryKind](t, historyKinds)
	checkTable[tsunev1.StepKind](t, stepKinds)
	checkTable[tsunev1.Isolation](t, isolations)
}

func TestStepStateOfAnUnlistedNameIsUnknownAndOfNoNameIsUnspecified(t *testing.T) {
	if got := stepState(""); got != tsunev1.StepState_STEP_STATE_UNSPECIFIED {
		t.Errorf("no name = %s", got)
	}
	if got := stepState("exploded"); got != tsunev1.StepState_STEP_STATE_UNKNOWN {
		t.Errorf("an unlisted name = %s", got)
	}
}
