package jobwords

import (
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/jobs/record"
)

func TestEachGroupHasAPlaceAndTheJobsThatNeedAPersonAreFirst(t *testing.T) {
	groups := Groups()
	if known := tsunev1.JobGroup(0).Descriptor().Values().Len() - 1; len(groups) != known {
		t.Errorf("there are %d groups in the order, want each of the %d", len(groups), known)
	}
	for i, group := range groups {
		if PlaceOf(group) != i {
			t.Errorf("the place of %s is %d, want %d", Group(group), PlaceOf(group), i)
		}
	}
	if Group(groups[0]) != "needs-person" {
		t.Errorf("the first group is %q", Group(groups[0]))
	}
}

func TestAValueOfANewerServerHasAWord(t *testing.T) {
	if got := State(99); got != "unknown (99)" {
		t.Errorf("the state is %q", got)
	}
}

func TestEachWaitReasonOfTheAPIHasWords(t *testing.T) {
	unknown := WaitReason(&tsunev1.WaitReason{})
	fields := (&tsunev1.WaitReason{}).ProtoReflect().Descriptor().Fields()
	for i := range fields.Len() {
		field, reason := fields.Get(i), &tsunev1.WaitReason{}
		if field.Kind() != protoreflect.MessageKind {
			continue
		}
		reason.ProtoReflect().Mutable(field)
		if got := WaitReason(reason); got == unknown {
			t.Errorf("the reason %s has no words", field.Name())
		}
	}
}

func TestWhatAPersonCanDoNext(t *testing.T) {
	gate := func(sendBackTo string, decision tsunev1.GateDecision) *tsunev1.Job {
		return &tsunev1.Job{State: tsunev1.JobState_JOB_STATE_WAITING, Gate: &tsunev1.Gate{SendBackTo: sendBackTo, Decision: decision}}
	}
	pull := func(source string) *tsunev1.Job {
		return &tsunev1.Job{State: tsunev1.JobState_JOB_STATE_PR_READY, Group: tsunev1.JobGroup_JOB_GROUP_NEEDS_PERSON, Source: source, PullRequest: &tsunev1.PullRequest{Number: 7}}
	}
	for name, test := range map[string]struct {
		job  *tsunev1.Job
		want Action
	}{
		"a gate":                           {gate("", 0), DecideGate},
		"a gate that can send back":        {gate("build", 0), DecideGateOrSendBack},
		"a gate that somebody decided":     {gate("", tsunev1.GateDecision_GATE_DECISION_APPROVED), NoAction},
		"a held push":                      {&tsunev1.Job{State: tsunev1.JobState_JOB_STATE_FAILED, HeldPush: &tsunev1.HeldPush{}}, DecideHeldPush},
		"a failed job":                     {&tsunev1.Job{State: tsunev1.JobState_JOB_STATE_FAILED}, RunAgain},
		"a pull request":                   {pull("web"), ReviewPullRequest},
		"a pull request that is an eval's": {pull(record.OriginEval), NoAction},
		"a job that works":                 {&tsunev1.Job{State: tsunev1.JobState_JOB_STATE_RUNNING}, NoAction},
	} {
		t.Run(name, func(t *testing.T) {
			if got := NextOf(test.job); got != test.want {
				t.Errorf("the next action is %d, want %d", got, test.want)
			}
		})
	}
}

func TestTheFactsKeepTheTextOfOthersAsItIsAndNameNoCommand(t *testing.T) {
	const message, details = "look\x1b[31m here", "one\ntwo"
	facts := FactsOf("j_1", &tsunev1.GetJobResponse{Job: &tsunev1.Job{
		Id: "j_2", Title: "Fix it", State: tsunev1.JobState_JOB_STATE_WAITING, Group: tsunev1.JobGroup_JOB_GROUP_NEEDS_PERSON,
		Gate: &tsunev1.Gate{Step: "review", Message: message, Details: details, Triggers: []*tsunev1.GateTrigger{{Step: "ship", Jobs: []*tsunev1.PlannedJob{
			{Repo: "o/a", Title: "first", OnMerge: []*tsunev1.PlannedJob{{Repo: "o/b", Prompt: "second\nmore"}}},
		}}}},
	}})
	find := func(want Fact) {
		t.Helper()
		if !slices.ContainsFunc(facts, func(fact Fact) bool {
			return fact.Label == want.Label && fact.Kind == want.Kind && fact.Who == want.Who && fact.Text == want.Text
		}) {
			t.Errorf("the facts are %+v, want %+v", facts, want)
		}
	}
	find(Fact{Label: "Job", Kind: Exact, Text: "j_1"})
	find(Fact{Label: "State", Text: "waiting (needs-person)"})
	find(Fact{Label: "Gate", Kind: Said, Who: "review", Text: message})
	find(Fact{Kind: Quoted, Text: details})
	find(Fact{Label: "Starts", Text: "after an approval, step ship starts 1 job"})
	for _, fact := range facts {
		if strings.Contains(fact.Text, "tsune ") || strings.Contains(fact.Text, "--") {
			t.Errorf("the fact %+v names a command", fact)
		}
		if len(fact.Jobs) > 0 && (fact.Jobs[0].Text != "o/a: first" || fact.Jobs[0].Then[0].Text != "then, when it merges, o/b: second") {
			t.Errorf("the planned jobs are %+v", fact.Jobs)
		}
	}
}
