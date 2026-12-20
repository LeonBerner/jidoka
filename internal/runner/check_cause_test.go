package runner

import (
	"reflect"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func writeCause(body string) runnerv1.Step {
	return runnerv1.Step{Name: "implement", Run: `test "$JIDOKA_FAILED_CHECK" = "ci / test" || exit 3; cat > "$JIDOKA_DIR/check-cause.json" <<'EOF'` + "\n" + body + "\nEOF"}
}

// publish would push: a run that ends on a cause never gets to it.
var publish = runnerv1.Step{Name: "publish", Run: `touch "$JIDOKA_DIR/published"`}

func fixRun(steps ...runnerv1.Step) runnerv1.RunRequest {
	request := stepsRequest(steps...)
	request.FailedCheck = "ci / test"
	return request
}

func TestACauseOtherThanARegressionEndsTheFixRunWithNothingPushed(t *testing.T) {
	for _, cause := range []string{runnerv1.CauseFlaky, runnerv1.CauseFailsOnBase, runnerv1.CauseUnknown} {
		got, _ := run(t, fixRun(writeCause(`{"cause":"`+cause+`","evidence":"TestDial fails on main too.","paths":["net/dial_test.go"]}`), publish))
		want := &runnerv1.CheckCause{Cause: cause, Evidence: "TestDial fails on main too.", Paths: []string{"net/dial_test.go"}}
		if got.State != StateSucceeded || !reflect.DeepEqual(got.CheckCause, want) || got.Report == nil || got.Report.Outcome != runnerv1.OutcomeNoChange {
			t.Fatalf("%s: state %s, cause %+v, report %+v", cause, got.State, got.CheckCause, got.Report)
		}
		if got.Stages[1].State != runnerv1.StageSkipped {
			t.Fatalf("%s: publish ran: %+v", cause, got.Stages[1])
		}
	}
}

func TestARegressionOrAFileThatIsNotValidGoesOnToFixTheCheck(t *testing.T) {
	for name, body := range map[string]string{
		"a regression":      `{"cause":"regression","evidence":"The change renamed Dial."}`,
		"an unknown cause":  `{"cause":"cosmic rays","evidence":"x"}`,
		"no evidence":       `{"cause":"flaky"}`,
		"not a JSON object": `flaky`,
		"an unknown field":  `{"cause":"flaky","evidence":"x","merge":true}`,
	} {
		got, _ := run(t, fixRun(writeCause(body), publish))
		if got.State != StateSucceeded || got.CheckCause != nil || got.Stages[1].State != string(StateSucceeded) {
			t.Fatalf("%s: state %s, cause %+v, stages %+v", name, got.State, got.CheckCause, got.Stages)
		}
	}
}

// Only a run PR Steward sent to fix a check reads the file, so no other agent
// ends its run by writing one.
func TestOnlyAFixRunEndsOnACause(t *testing.T) {
	request := stepsRequest(runnerv1.Step{Name: "implement", Run: `echo '{"cause":"flaky","evidence":"x"}' > "$JIDOKA_DIR/check-cause.json"`}, publish)
	got, _ := run(t, request)
	if got.State != StateSucceeded || got.CheckCause != nil || got.Stages[1].State != string(StateSucceeded) {
		t.Fatalf("state %s, cause %+v, stages %+v", got.State, got.CheckCause, got.Stages)
	}
}
