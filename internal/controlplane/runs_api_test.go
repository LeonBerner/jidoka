package controlplane_test

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
)

func outputEvent(seq int64, stream, text string) json.RawMessage {
	raw, _ := json.Marshal(runnerv1.RunEvent{
		Sequence: seq,
		Time:     "2026-11-25T10:00:00Z",
		Type:     "process.output",
		Stream:   stream,
		Encoding: "base64",
		Data:     base64.StdEncoding.EncodeToString([]byte(text)),
	})
	return raw
}

func stepEvent(seq int64, name string) json.RawMessage {
	raw, _ := json.Marshal(runnerv1.RunEvent{
		Sequence: seq,
		Time:     "2026-11-25T10:00:00Z",
		Type:     "step.started",
		Message:  "name=" + name,
	})
	return raw
}

func sendEvents(t *testing.T, runner *planetest.Runner, runID string, events ...json.RawMessage) {
	t.Helper()
	if ack := runner.SendEvents(t, runID, events...); ack.Error != "" {
		t.Fatalf("events: %s", ack.Error)
	}
}

func startsARun(t *testing.T, p *planetest.Plane) (*planetest.Runner, string) {
	t.Helper()
	p.StartJob(t, planetest.NewJob("goes-on"))
	runner := p.NewRunner(t, "runner-1")
	return runner, runner.Next(t).RunID
}

func outputOf(t *testing.T, p *planetest.Plane, request *jidokav1.GetRunOutputRequest) (*jidokav1.GetRunOutputResponse, error) {
	t.Helper()
	return planetest.Call(t, p.Operator.Runs.GetRunOutput, request)
}

func TestGetRunOutputDecodesOutputByStepAndFollowsTheCursor(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner, run := startsARun(t, p)
	sendEvents(t, runner, run,
		stepEvent(1, "checkout"),
		outputEvent(2, "stdout", "Cloning owner/repo...\n"),
		stepEvent(3, "implement"),
		outputEvent(4, "stdout", "Writing mcp_http.go\n"),
		outputEvent(5, "stderr", "go test ok\n"),
	)

	all, err := outputOf(t, p, &jidokav1.GetRunOutputRequest{RunId: run})
	if err != nil {
		t.Fatal(err)
	}
	if all.Output != "Cloning owner/repo...\nWriting mcp_http.go\ngo test ok\n" || all.NextCursor != 5 || all.HasMore || all.Truncated || all.RunState != jidokav1.RunState_RUN_STATE_RUNNING {
		t.Fatalf("all = %v", all)
	}
	if len(all.Steps) != 2 || all.Steps[0].Name != "checkout" || all.Steps[1].Name != "implement" || all.Steps[1].Output != "Writing mcp_http.go\ngo test ok\n" {
		t.Fatalf("steps = %v", all.Steps)
	}

	implement, err := outputOf(t, p, &jidokav1.GetRunOutputRequest{RunId: run, Step: "implement"})
	if err != nil || implement.Output != "Writing mcp_http.go\ngo test ok\n" || len(implement.Steps) != 1 {
		t.Fatalf("implement = %v, err = %v", implement, err)
	}

	sendEvents(t, runner, run, outputEvent(6, "stdout", "PASS\n"))
	tail, err := outputOf(t, p, &jidokav1.GetRunOutputRequest{RunId: run, AfterCursor: all.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if tail.Output != "PASS\n" || tail.NextCursor != 6 || len(tail.Steps) != 1 || tail.Steps[0].Name != "implement" {
		t.Fatalf("tail = %v", tail)
	}

	first, err := outputOf(t, p, &jidokav1.GetRunOutputRequest{RunId: run, MaxBytes: 30})
	if err != nil || !first.HasMore || first.Output == "" || first.NextCursor >= 6 {
		t.Fatalf("first page = %v, err = %v", first, err)
	}
	rest, err := outputOf(t, p, &jidokav1.GetRunOutputRequest{RunId: run, AfterCursor: first.NextCursor})
	if err != nil || rest.HasMore || rest.NextCursor != 6 || first.Output+rest.Output != all.Output+tail.Output {
		t.Fatalf("rest = %v, err = %v, first = %q", rest, err, first.Output)
	}
}

func TestGetRunOutputCutsAPieceLongerThanAPage(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner, run := startsARun(t, p)
	sendEvents(t, runner, run, outputEvent(1, "stdout", strings.Repeat("é", 10)), outputEvent(2, "stdout", "next\n"))

	page, err := outputOf(t, p, &jidokav1.GetRunOutputRequest{RunId: run, MaxBytes: 5})
	if err != nil {
		t.Fatal(err)
	}
	if page.Output != "éé" || !page.Truncated || !page.HasMore || page.NextCursor != 1 {
		t.Fatalf("page = %v", page)
	}
}

func TestGetRunOutputRefusesWhatCannotBeRead(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	_, run := startsARun(t, p)
	for name, test := range map[string]struct {
		request *jidokav1.GetRunOutputRequest
		want    connect.Code
	}{
		"no such run":        {&jidokav1.GetRunOutputRequest{RunId: "r_missing"}, connect.CodeNotFound},
		"negative cursor":    {&jidokav1.GetRunOutputRequest{RunId: run, AfterCursor: -1}, connect.CodeInvalidArgument},
		"negative page size": {&jidokav1.GetRunOutputRequest{RunId: run, MaxBytes: -1}, connect.CodeInvalidArgument},
		"page size too big":  {&jidokav1.GetRunOutputRequest{RunId: run, MaxBytes: 128<<10 + 1}, connect.CodeInvalidArgument},
	} {
		if _, err := outputOf(t, p, test.request); planetest.CodeOf(err) != test.want {
			t.Errorf("%s: err = %v, want %v", name, err, test.want)
		}
	}
}
