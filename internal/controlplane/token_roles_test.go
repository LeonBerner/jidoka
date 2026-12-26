package controlplane_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/descriptorpb"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
)

func checkCallsNoMethodOfAPerson(t *testing.T, caller *planetest.Client, name string) {
	t.Helper()
	checked := 0
	var answered []string
	for _, method := range planetest.Methods() {
		if _, public := publicAnswers[string(method.FullName())]; public {
			continue
		}
		checked++
		path := planetest.PathOf(method)
		answers := map[string]planetest.Answer{http.MethodPost: caller.Post(t, path, map[string]any{})}
		if options, ok := method.Options().(*descriptorpb.MethodOptions); ok && options.GetIdempotencyLevel() == descriptorpb.MethodOptions_NO_SIDE_EFFECTS {
			answers[http.MethodGet] = caller.Get(t, path+"?encoding=json&message="+url.QueryEscape("{}"))
		}
		for verb, answer := range answers {
			if answer.Status != http.StatusForbidden || answer.Field("code") != connect.CodePermissionDenied.String() || !strings.Contains(answer.Field("message"), `"`+name+`"`) {
				answered = append(answered, verb+" "+string(method.FullName()))
			}
		}
	}
	if checked == 0 {
		t.Fatal("the contract has no method of a person")
	}
	if len(answered) != 0 {
		slices.Sort(answered)
		t.Errorf("%d calls did not end with a refusal of the token %q:\n%s", len(answered), name, strings.Join(answered, "\n"))
	}
	if answer := caller.Get(t, "/forge/github.com/"+planetest.Repository+".git/info/refs?service=git-upload-pack"); answer.Status != http.StatusForbidden {
		t.Errorf("a read of a repository = %d: %s, want 403", answer.Status, answer.Body)
	}
}

func TestARunnerTokenCallsNoMethodOfAPerson(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "vm-1")
	checkCallsNoMethodOfAPerson(t, p.WithToken(runner.Token), "vm-1")
	if _, err := runner.Exchange(t); err != nil {
		t.Errorf("the runner asks for work: %v", err)
	}
	if _, err := runner.RefreshToken(t, "r_none"); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("the runner renews the token of an unknown run: %v, want not_found", err)
	}
}

func TestOnlyATokenOfAPersonDecidesAGate(t *testing.T) {
	at := newPlace(t, planetest.Repository)
	job := at.waiting(t)
	at.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_WAITING)
	runner := at.WithToken(at.runner.Token)
	if _, err := planetest.Call(t, runner.Jobs.ApproveGate, &tsunev1.ApproveGateRequest{JobId: job.Id}); planetest.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("the token of the runner that ran the job approves the gate: %v, want permission_denied", err)
	}
	if state := planetest.Must(t, at.Operator.Jobs.GetJob, &tsunev1.GetJobRequest{JobId: job.Id}).Job.State; state != tsunev1.JobState_JOB_STATE_WAITING {
		t.Errorf("the job is %v, want it to wait", state)
	}
	planetest.Must(t, at.Operator.Jobs.ApproveGate, &tsunev1.ApproveGateRequest{JobId: job.Id})
}
