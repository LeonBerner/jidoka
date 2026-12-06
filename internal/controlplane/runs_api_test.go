package controlplane

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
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

func (f *fixture) ingest(t *testing.T, runID string, events ...json.RawMessage) {
	t.Helper()
	if response, body := f.call(t, http.MethodPost, "/api/v1/runs/"+runID+"/events", f.token, runnerv1.RunEventBatch{Events: events}); response.StatusCode != http.StatusOK {
		t.Fatalf("ingest = %d: %s", response.StatusCode, body)
	}
}

func (f *fixture) getRunOutput(t *testing.T, request *jidokav1.GetRunOutputRequest) (*jidokav1.GetRunOutputResponse, error) {
	t.Helper()
	response, err := f.runClient().GetRunOutput(t.Context(), withToken(connect.NewRequest(request), f.token))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

// A run's output comes back as text, whole or one step's, and a reader follows a
// run that is still printing by passing back the cursor it was given.
func TestGetRunOutputDecodesOutputByStepAndFollowsTheCursor(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	f.ingest(t, run.RunID,
		stepEvent(1, "checkout"),
		outputEvent(2, "stdout", "Cloning owner/repo...\n"),
		stepEvent(3, "implement"),
		outputEvent(4, "stdout", "Writing mcp_http.go\n"),
		outputEvent(5, "stderr", "go test ok\n"),
	)

	all, err := f.getRunOutput(t, &jidokav1.GetRunOutputRequest{RunId: run.RunID})
	if err != nil {
		t.Fatal(err)
	}
	if all.Output != "Cloning owner/repo...\nWriting mcp_http.go\ngo test ok\n" || all.NextCursor != 5 || all.HasMore || all.Truncated || all.RunState != jidokav1.RunState_RUN_STATE_RUNNING {
		t.Fatalf("all = %v", all)
	}
	if len(all.Steps) != 2 || all.Steps[0].Name != "checkout" || all.Steps[1].Name != "implement" || all.Steps[1].Output != "Writing mcp_http.go\ngo test ok\n" {
		t.Fatalf("steps = %v", all.Steps)
	}

	implement, err := f.getRunOutput(t, &jidokav1.GetRunOutputRequest{RunId: run.RunID, Step: "implement"})
	if err != nil || implement.Output != "Writing mcp_http.go\ngo test ok\n" || len(implement.Steps) != 1 {
		t.Fatalf("implement = %v, err = %v", implement, err)
	}

	f.ingest(t, run.RunID, outputEvent(6, "stdout", "PASS\n"))
	tail, err := f.getRunOutput(t, &jidokav1.GetRunOutputRequest{RunId: run.RunID, AfterCursor: all.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if tail.Output != "PASS\n" || tail.NextCursor != 6 || len(tail.Steps) != 1 || tail.Steps[0].Name != "implement" {
		t.Fatalf("tail = %v", tail)
	}

	// A page of at most max_bytes ends where the next one starts, so the pages
	// together are the whole output.
	first, err := f.getRunOutput(t, &jidokav1.GetRunOutputRequest{RunId: run.RunID, MaxBytes: 30})
	if err != nil || !first.HasMore || first.Output == "" || first.NextCursor >= 6 {
		t.Fatalf("first page = %v, err = %v", first, err)
	}
	rest, err := f.getRunOutput(t, &jidokav1.GetRunOutputRequest{RunId: run.RunID, AfterCursor: first.NextCursor})
	if err != nil || rest.HasMore || rest.NextCursor != 6 || first.Output+rest.Output != all.Output+tail.Output {
		t.Fatalf("rest = %v, err = %v, first = %q", rest, err, first.Output)
	}
}

// One piece of output longer than a page is cut to fit, without splitting a
// character, and says so.
func TestGetRunOutputCutsAPieceLongerThanAPage(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	f.ingest(t, run.RunID, outputEvent(1, "stdout", strings.Repeat("é", 10)), outputEvent(2, "stdout", "next\n"))

	page, err := f.getRunOutput(t, &jidokav1.GetRunOutputRequest{RunId: run.RunID, MaxBytes: 5})
	if err != nil {
		t.Fatal(err)
	}
	if page.Output != "éé" || !page.Truncated || !page.HasMore || page.NextCursor != 1 {
		t.Fatalf("page = %v", page)
	}
}

func TestGetRunOutputRefusesWhatCannotBeRead(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	for name, test := range map[string]struct {
		request *jidokav1.GetRunOutputRequest
		want    connect.Code
	}{
		"no such run":        {&jidokav1.GetRunOutputRequest{RunId: "r_missing"}, connect.CodeNotFound},
		"negative cursor":    {&jidokav1.GetRunOutputRequest{RunId: run.RunID, AfterCursor: -1}, connect.CodeInvalidArgument},
		"negative page size": {&jidokav1.GetRunOutputRequest{RunId: run.RunID, MaxBytes: -1}, connect.CodeInvalidArgument},
		"page size too big":  {&jidokav1.GetRunOutputRequest{RunId: run.RunID, MaxBytes: 128<<10 + 1}, connect.CodeInvalidArgument},
	} {
		if _, err := f.getRunOutput(t, test.request); codeOf(err) != test.want {
			t.Errorf("%s: err = %v, want %v", name, err, test.want)
		}
	}
}
