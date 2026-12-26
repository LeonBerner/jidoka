package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
)

const eventsPath = "/api" + tsunev1connect.RunServiceListRunEventsProcedure

func TestTheLogHasEachStepAndItsOutput(t *testing.T) {
	failure := outputs("FAIL upload\n")
	failure.Stream = "stderr"
	url := jobThatRan(stepStarts("checkout"), outputs("Cloning"), stepStarts("test"), outputs("ok  retry\n"), failure).serve(t).URL
	for flags, want := range map[string]string{
		"":                  "== step checkout ==\nCloning\n== step test ==\nok  retry\nFAIL upload\n",
		"--step test":       "ok  retry\nFAIL upload\n",
		"--raw":             "Cloningok  retry\nFAIL upload\n",
		"--raw --step test": "ok  retry\nFAIL upload\n",
	} {
		if got := requireAnswer(t, runJob(t, url, append([]string{"log", jobID}, strings.Fields(flags)...)...)); got != want {
			t.Errorf("job log %s prints %q, want %q", flags, got, want)
		}
	}
}

func TestTheLogIsThatOfTheLastRunOrOfTheRunThatAPersonNames(t *testing.T) {
	plane := jobThatRan(outputs("the last run\n"))
	plane.jobs[0].Runs = append([]*tsunev1.Run{runIn(firstRun, tsunev1.RunState_RUN_STATE_FAILED)}, plane.jobs[0].Runs...)
	plane.events[firstRun] = numbered(outputs("the first run\n"))
	other := jobIn(otherJob, stateDone, inEnded)
	other.Runs = []*tsunev1.Run{runIn("run_0ther", tsunev1.RunState_RUN_STATE_SUCCEEDED)}
	plane.jobs = append(plane.jobs, other)
	plane.events["run_0ther"] = numbered(outputs("another job\n"))
	server := plane.serve(t)
	for run, want := range map[string]string{"": "the last run\n", lastRun: "the last run\n", firstRun: "the first run\n"} {
		args := []string{"log", jobID}
		if run != "" {
			args = append(args, "--run", run)
		}
		if got := requireAnswer(t, runJob(t, server.URL, args...)); got != want {
			t.Errorf("run %q gives %q, want %q", run, got, want)
		}
	}
	before := callsTo(server, eventsPath)
	for _, run := range []string{"run_0ther", "run_missing"} {
		requireTextError(t, runJob(t, server.URL, "log", jobID, "--run", run), 3)
		requireError(t, runJob(t, server.URL, "log", jobID, "--run", run, "--json"), 3, "not_found")
	}
	if after := callsTo(server, eventsPath); after != before {
		t.Errorf("the command reads the events of a run that is not of this job")
	}
}

func callsTo(server *recordingServer, path string) int {
	count := 0
	for _, call := range server.seen() {
		if call.path == path {
			count++
		}
	}
	return count
}

func TestALogWithNoOutputIsNoError(t *testing.T) {
	noRun := planeWith(jobIn(jobID, stateQueued, inWorking))
	queued := planeWith(jobIn(jobID, stateQueued, inWorking))
	queued.jobs[0].Runs = []*tsunev1.Run{{Id: lastRun, State: tsunev1.RunState_RUN_STATE_QUEUED}}
	for name, plane := range map[string]*jobsPlane{"no run": noRun, "a run that did not start": queued, "a run with no output": jobThatRan()} {
		t.Run(name, func(t *testing.T) {
			url := plane.serve(t).URL
			requireNote(t, runJob(t, url, "log", jobID), "")
			if got := runJob(t, url, "log", jobID, "--json"); got.code != 0 || got.stdout != "" {
				t.Errorf("got %+v, want exit code 0 and no line", got)
			}
		})
	}
}

func TestAStepThatTheRunDoesNotHaveIsNotFound(t *testing.T) {
	url := jobThatRan(stepStarts("checkout"), stepStarts("test"), outputs("ok\n")).serve(t).URL
	message := requireError(t, runJob(t, url, "log", jobID, "--step", "tests", "--json"), 3, "not_found")
	requireSays(t, message, "tests", "checkout", "test")
	requireTextError(t, runJob(t, url, "log", jobID, "--step", "tests"), 3)
	requireNote(t, runJob(t, url, "log", jobID, "--step", "checkout"), "")
}

func TestTheLogCannotControlATerminal(t *testing.T) {
	for name, test := range map[string]struct {
		events []*tsunev1.RunEvent
		want   string
	}{
		"colours":                       {[]*tsunev1.RunEvent{outputs("\x1b[1;31mred\x1b[0m\tend\n")}, "red\tend\n"},
		"a sequence in two events":      {[]*tsunev1.RunEvent{outputs("a\x1b"), outputs("[2"), outputs("Jb\n")}, "ab\n"},
		"a title of the window":         {[]*tsunev1.RunEvent{outputs("a\x1b]0;evil\x07b\x1b]52;c;ZXZpbA==\x1b\\c\n")}, "abc\n"},
		"a device string":               {[]*tsunev1.RunEvent{outputs("a\x1bPq#0\x1b\\b\n")}, "ab\n"},
		"a progress line":               {[]*tsunev1.RunEvent{outputs("10%\r20%\r"), outputs("\ndone\r\n")}, "10%\n20%\ndone\n"},
		"a character in two events":     {[]*tsunev1.RunEvent{outputs("Gr\xc3"), outputs("\xb6\xc3\x9fe\n")}, "Größe\n"},
		"bytes that are not UTF-8":      {[]*tsunev1.RunEvent{outputs("caf\xe9 \xff\n")}, "caf\ufffd \ufffd\n"},
		"a title that never ends":       {[]*tsunev1.RunEvent{outputs("a\x1b]0;evil\nshown\n"), stepStarts("test"), outputs("ok\n")}, "a\nshown\n== step test ==\nok\n"},
		"a sequence that a step leaves": {[]*tsunev1.RunEvent{outputs("a\x1b["), stepStarts("test"), outputs("mine\n")}, "a\n== step test ==\nmine\n"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, page := range []int{1, 0} {
				plane := jobThatRan(test.events...)
				plane.pageOf = page
				if got := requireAnswer(t, plane.run(t, "log", jobID)); got != test.want {
					t.Errorf("with %d events on a page, the log is %q, want %q", page, got, test.want)
				}
			}
		})
	}
	got := requireAnswer(t, jobThatRan(stepStarts("a"+hostile), outputs("x\u202ey\x7f\x08\u009bz\n")).run(t, "log", jobID))
	requireNoControls(t, got)
	if strings.Count(got, "\n") != 2 {
		t.Errorf("the log is %q, want the line of the step and one line", got)
	}
}

func TestARawLogHasTheExactBytes(t *testing.T) {
	const exact = "\x1b[31mred\x1b[0m\r\ncaf\xe9\x00"
	url := jobThatRan(stepStarts("test"), outputs(exact[:3]), outputs(exact[3:])).serve(t).URL
	if got := requireAnswer(t, runJob(t, url, "log", jobID, "--raw")); got != exact {
		t.Errorf("the log is %q, want %q", got, exact)
	}
	if _, seen := runOnTerminal(t, terminalSize{80, 24}, jobArgs(url, "log", jobID, "--raw")...); !strings.Contains(seen, "\x1b[31mred") {
		t.Errorf("a terminal gets %q, want the bytes that the person asks for", seen)
	}
	requireError(t, runJob(t, url, "log", jobID, "--raw", "--json"), 2, "usage")
}

func TestTheLogAsJSONIsOneEventOnEachLine(t *testing.T) {
	event := outputs("\x1b[31mcaf\xe9\n")
	event.Message = hostile
	want := []*tsunev1.RunEvent{stepStarts("test"), event, outputs("")}
	url := jobThatRan(want...).serve(t).URL
	requireLines(t, requireAnswer(t, runJob(t, url, "log", jobID, "--json")), want...)
	requireLines(t, requireAnswer(t, runJob(t, url, "log", jobID, "--json", "--step", "test")), want...)
}

func requireLines[M proto.Message](t *testing.T, stdout string, want ...M) {
	t.Helper()
	requireNoControls(t, stdout)
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if len(lines) != len(want) || !strings.HasSuffix(stdout, "\n") {
		t.Fatalf("stdout has %d lines, want %d: %q", len(lines), len(want), stdout)
	}
	for i, line := range lines {
		got := want[i].ProtoReflect().New().Interface()
		if err := protojson.Unmarshal([]byte(line), got); err != nil || !proto.Equal(got, want[i]) {
			t.Errorf("line %d is %s (%v), want %v", i+1, line, err, want[i])
		}
	}
}

func TestALogThatTheRunnerCutSaysSo(t *testing.T) {
	cut := &tsunev1.RunEvent{Type: "process.output_truncated", Message: "output is over 1 MiB" + hostile}
	got := jobThatRan(outputs("start\n"), cut, outputs("end\n")).run(t, "log", jobID)
	requireNote(t, got, "start\nend\n", "output is over 1 MiB")
}

func longRun() *jobsPlane {
	var events []*tsunev1.RunEvent
	for i := range 1000 {
		events = append(events, outputs(fmt.Sprintf("line %d\n", i)))
	}
	return jobThatRan(events...)
}

func TestALongLogIsComplete(t *testing.T) {
	for _, page := range []int{0, 7} {
		plane := longRun()
		plane.pageOf = page
		url := plane.serve(t).URL
		text := requireAnswer(t, runJob(t, url, "log", jobID))
		if strings.Count(text, "\n") != 1000 || !strings.HasPrefix(text, "line 0\nline 1\n") || !strings.HasSuffix(text, "line 998\nline 999\n") {
			t.Errorf("with pages of %d the log has %d lines, want the 1000 in order", page, strings.Count(text, "\n"))
		}
		requireLines(t, requireAnswer(t, runJob(t, url, "log", jobID, "--json")), plane.events[lastRun]...)
	}
}

type safeBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func TestALogPrintsAPageBeforeItReadsMuchMore(t *testing.T) {
	plane := longRun()
	var stdout, stderr safeBuffer
	early := ""
	plane.beforePage = func(_ context.Context, _ string, page int) error {
		if page == 4 {
			early = stdout.String()
		}
		return nil
	}
	code := Execute(t.Context(), jobArgs(plane.serve(t).URL, "log", jobID), strings.NewReader(""), &stdout, &stderr, "test")
	if code != 0 || !strings.HasPrefix(early, "line 0\n") {
		t.Errorf("exit code = %d, stderr = %q, and stdout has %q at page 4; want the first page there", code, stderr.String(), early)
	}
}

func TestTheLogOfARunThatStillWritesEnds(t *testing.T) {
	plane := jobThatRan(outputs("first\n"))
	plane.jobs[0].Job.State, plane.jobs[0].Job.Group = stateRunning, inWorking
	plane.jobs[0].Runs[0].State = tsunev1.RunState_RUN_STATE_RUNNING
	plane.beforePage = func(context.Context, string, int) error {
		plane.write(lastRun, outputs("more\n"))
		return nil
	}
	if got := requireAnswer(t, plane.run(t, "log", jobID)); !strings.HasPrefix(got, "first\nmore\n") {
		t.Errorf("the log is %q, want what the run printed until now", got)
	}
}

func TestAnErrorInALogKeepsWhatIsPrinted(t *testing.T) {
	for code, want := range map[connect.Code]struct {
		exit int
		name string
	}{connect.CodeUnavailable: {5, "unavailable"}, connect.CodeNotFound: {3, "not_found"}, connect.CodeUnauthenticated: {6, "not_allowed"}} {
		plane := longRun()
		plane.beforePage = func(_ context.Context, _ string, page int) error {
			if page == 3 {
				return connect.NewError(code, errors.New("the reason"))
			}
			return nil
		}
		got := plane.run(t, "log", jobID, "--json")
		if got.code != want.exit || strings.Count(got.stdout, "\n") != 2*eventsAt {
			t.Errorf("%v: exit code %d and %d lines, want %d and the two pages", code, got.code, strings.Count(got.stdout, "\n"), want.exit)
		}
		requireErrorObject(t, got, want.exit, want.name)
	}
}

type pipeThatCloses struct{ lines int }

func (p *pipeThatCloses) Write(text []byte) (int, error) {
	if p.lines += bytes.Count(text, []byte("\n")); p.lines > 10 {
		return 0, errors.New("the reader is gone")
	}
	return len(text), nil
}

func TestALogStopsWhenItsReaderIsGone(t *testing.T) {
	for _, form := range [][]string{nil, {"--json"}, {"--raw"}} {
		server := longRun().serve(t)
		var stderr bytes.Buffer
		code := Execute(t.Context(), jobArgs(server.URL, append([]string{"log", jobID}, form...)...), strings.NewReader(""), &pipeThatCloses{}, &stderr, "test")
		if pages := callsTo(server, eventsPath); code != 1 || pages > 2 {
			t.Errorf("%q: exit code %d after %d pages, want 1 and no page after the reader is gone; stderr = %q", form, code, pages, stderr.String())
		}
	}
}

func TestAPersonCanStopALog(t *testing.T) {
	plane := longRun()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	plane.beforePage = func(waits context.Context, _ string, page int) error {
		if page == 2 {
			stop()
			<-waits.Done()
		}
		return waits.Err()
	}
	var stdout, stderr bytes.Buffer
	code := Execute(ctx, jobArgs(plane.serve(t).URL, "log", jobID, "--json"), strings.NewReader(""), &stdout, &stderr, "test")
	requireErrorObject(t, commandRun{code: code, stderr: stderr.String()}, 130, "interrupted")
	if code != 130 || strings.Count(stdout.String(), "\n") != eventsAt {
		t.Errorf("exit code = %d with %d lines, want 130 and the first page", code, strings.Count(stdout.String(), "\n"))
	}
}
