package controlplane_test

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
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

func outputOf(t *testing.T, p *planetest.Plane, request *tsunev1.GetRunOutputRequest) (*tsunev1.GetRunOutputResponse, error) {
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
		outputEvent(4, "stdout", "Writing jobs_api.go\n"),
		outputEvent(5, "stderr", "go test ok\n"),
	)

	all, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run})
	if err != nil {
		t.Fatal(err)
	}
	if all.Output != "Cloning owner/repo...\nWriting jobs_api.go\ngo test ok\n" || all.NextCursor != 5 || all.HasMore || all.Truncated || all.RunState != tsunev1.RunState_RUN_STATE_RUNNING {
		t.Fatalf("all = %v", all)
	}
	if len(all.Steps) != 2 || all.Steps[0].Name != "checkout" || all.Steps[1].Name != "implement" || all.Steps[1].Output != "Writing jobs_api.go\ngo test ok\n" {
		t.Fatalf("steps = %v", all.Steps)
	}

	implement, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run, Step: "implement"})
	if err != nil || implement.Output != "Writing jobs_api.go\ngo test ok\n" || len(implement.Steps) != 1 {
		t.Fatalf("implement = %v, err = %v", implement, err)
	}

	sendEvents(t, runner, run, outputEvent(6, "stdout", "PASS\n"))
	tail, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run, AfterCursor: all.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if tail.Output != "PASS\n" || tail.NextCursor != 6 || len(tail.Steps) != 1 || tail.Steps[0].Name != "implement" {
		t.Fatalf("tail = %v", tail)
	}

	first, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run, MaxBytes: 30})
	if err != nil || !first.HasMore || first.Output == "" || first.NextCursor >= 6 {
		t.Fatalf("first page = %v, err = %v", first, err)
	}
	rest, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run, AfterCursor: first.NextCursor})
	if err != nil || rest.HasMore || rest.NextCursor != 6 || first.Output+rest.Output != all.Output+tail.Output {
		t.Fatalf("rest = %v, err = %v, first = %q", rest, err, first.Output)
	}
}

func TestGetRunOutputCutsAPieceLongerThanAPage(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner, run := startsARun(t, p)
	sendEvents(t, runner, run, outputEvent(1, "stdout", strings.Repeat("é", 10)), outputEvent(2, "stdout", "next\n"))

	page, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run, MaxBytes: 5})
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
		request *tsunev1.GetRunOutputRequest
		want    connect.Code
	}{
		"no such run":        {&tsunev1.GetRunOutputRequest{RunId: "r_missing"}, connect.CodeNotFound},
		"negative cursor":    {&tsunev1.GetRunOutputRequest{RunId: run, AfterCursor: -1}, connect.CodeInvalidArgument},
		"negative page size": {&tsunev1.GetRunOutputRequest{RunId: run, MaxBytes: -1}, connect.CodeInvalidArgument},
		"page size too big":  {&tsunev1.GetRunOutputRequest{RunId: run, MaxBytes: 128<<10 + 1}, connect.CodeInvalidArgument},
	} {
		if _, err := outputOf(t, p, test.request); planetest.CodeOf(err) != test.want {
			t.Errorf("%s: err = %v, want %v", name, err, test.want)
		}
	}
}

func lifecycleEvent(seq int64, kind string) json.RawMessage {
	raw, _ := json.Marshal(runnerv1.RunEvent{Sequence: seq, Time: "2026-11-25T10:00:00Z", Type: kind, Message: "state=succeeded"})
	return raw
}

func joinedSteps(page *tsunev1.GetRunOutputResponse) string {
	var joined strings.Builder
	for _, step := range page.Steps {
		joined.WriteString(step.Output)
	}
	return joined.String()
}

func TestGetRunOutputReplacesAByteThatIsNotText(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner, run := startsARun(t, p)
	sendEvents(t, runner, run,
		outputEvent(1, "stdout", "early \xff\n"),
		stepEvent(2, "build\xff"),
		outputEvent(3, "stdout", "before \xff after\n"),
		stepEvent(4, "test"),
		outputEvent(5, "stderr", "ok \xfe\n"),
	)

	for name, test := range map[string]struct {
		request *tsunev1.GetRunOutputRequest
		want    *tsunev1.GetRunOutputResponse
	}{
		"every step": {
			&tsunev1.GetRunOutputRequest{RunId: run},
			&tsunev1.GetRunOutputResponse{Output: "early \uFFFD\nbefore \uFFFD after\nok \uFFFD\n", Steps: []*tsunev1.StepOutput{
				{Name: "build\uFFFD", Output: "before \uFFFD after\n"},
				{Name: "test", Output: "ok \uFFFD\n"},
			}},
		},
		"one step": {
			&tsunev1.GetRunOutputRequest{RunId: run, Step: "build\uFFFD"},
			&tsunev1.GetRunOutputResponse{Output: "before \uFFFD after\n", Steps: []*tsunev1.StepOutput{{Name: "build\uFFFD", Output: "before \uFFFD after\n"}}},
		},
	} {
		test.want.RunState, test.want.NextCursor = tsunev1.RunState_RUN_STATE_RUNNING, 5
		if page, err := outputOf(t, p, test.request); err != nil || !proto.Equal(page, test.want) {
			t.Errorf("%s: page = %v, err = %v, want %v", name, page, err, test.want)
		}
	}
}

func TestListRunEventsKeepsTheBytesOfOutput(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner, run := startsARun(t, p)
	sendEvents(t, runner, run, stepEvent(1, "build\xff"), outputEvent(2, "stdout", "raw \xff \xc3"))

	page := planetest.Must(t, p.Operator.Runs.ListRunEvents, &tsunev1.ListRunEventsRequest{RunId: run})
	if len(page.Events) != 2 || page.Events[0].Message != "name=build\uFFFD" || string(page.Events[1].Data) != "raw \xff \xc3" {
		t.Fatalf("events = %v", page.Events)
	}
}

func TestGetRunOutputKeepsACharacterWholeThatEventsSplit(t *testing.T) {
	for name, test := range map[string]struct {
		events []json.RawMessage
		output string
		steps  []string
	}{
		"over two events": {
			[]json.RawMessage{stepEvent(1, "build"), outputEvent(2, "stdout", "caf\xc3"), outputEvent(3, "stdout", "\xa9 open\n")},
			"café open\n", []string{"café open\n"},
		},
		"over four events": {
			[]json.RawMessage{stepEvent(1, "build"), outputEvent(2, "stdout", "\xf0"), outputEvent(3, "stdout", "\x9f"), outputEvent(4, "stdout", "\x98"), outputEvent(5, "stdout", "\x80\n")},
			"😀\n", []string{"😀\n"},
		},
		"with no other half": {
			[]json.RawMessage{stepEvent(1, "build"), outputEvent(2, "stdout", "caf\xc3"), outputEvent(3, "stdout", " closed\n")},
			"caf\uFFFD closed\n", []string{"caf\uFFFD closed\n"},
		},
		"with its halves in two steps": {
			[]json.RawMessage{stepEvent(1, "build"), outputEvent(2, "stdout", "caf\xc3"), stepEvent(3, "test"), outputEvent(4, "stdout", "\xa9 open\n")},
			"caf\uFFFD\uFFFD open\n", []string{"caf\uFFFD", "\uFFFD open\n"},
		},
		"at the end of the run": {
			[]json.RawMessage{stepEvent(1, "build"), outputEvent(2, "stdout", "caf\xc3"), lifecycleEvent(3, "run.completed")},
			"caf\uFFFD", []string{"caf\uFFFD"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := planetest.Start(t, planetest.Options{})
			runner, run := startsARun(t, p)
			sendEvents(t, runner, run, test.events...)
			page, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run})
			if err != nil {
				t.Fatal(err)
			}
			var steps []string
			for _, step := range page.Steps {
				steps = append(steps, step.Output)
			}
			if page.Output != test.output || !slices.Equal(steps, test.steps) || page.NextCursor != int64(len(test.events)) || page.HasMore || page.Truncated {
				t.Fatalf("page = %v, want output %q in steps %q", page, test.output, test.steps)
			}
		})
	}
}

func TestGetRunOutputKeepsACharacterWholeForAReaderThatFollows(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner, run := startsARun(t, p)
	var read string
	var cursor int64
	for index, event := range []struct {
		raw  json.RawMessage
		want string
	}{
		{stepEvent(1, "build"), ""},
		{outputEvent(2, "stdout", "caf\xc3"), "caf"},
		{outputEvent(3, "stdout", "\xa9 "), "café "},
		{outputEvent(4, "stdout", "\xf0"), "café "},
		{outputEvent(5, "stdout", "\x9f"), "café "},
		{outputEvent(6, "stdout", "\x98"), "café "},
		{outputEvent(7, "stdout", "\x80"), "café 😀"},
		{outputEvent(8, "stdout", " \xe2\x82"), "café 😀 "},
		{lifecycleEvent(9, "run.completed"), "café 😀 \uFFFD"},
	} {
		sendEvents(t, runner, run, event.raw)
		for range 2 {
			page, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run, AfterCursor: cursor})
			if err != nil {
				t.Fatal(err)
			}
			read, cursor = read+page.Output, page.NextCursor
			if read != event.want || cursor != int64(index+1) || joinedSteps(page) != page.Output || page.HasMore || page.Truncated {
				t.Fatalf("after event %d the reader has %q, want %q; page = %v", index+1, read, event.want, page)
			}
		}
	}
}

func TestGetRunOutputPagesOfEachSizeGiveTheWholeText(t *testing.T) {
	const (
		whole = "one \uFFFD\ncafé 😀\nend \uFFFDnext\uFFFD\ndone\n"
		// roomy is more than two events of this run print.
		roomy = 24
	)
	p := planetest.Start(t, planetest.Options{})
	runner, run := startsARun(t, p)
	sendEvents(t, runner, run,
		stepEvent(1, "build"),
		outputEvent(2, "stdout", "one \xff\n"),
		outputEvent(3, "stdout", "caf\xc3"),
		outputEvent(4, "stdout", "\xa9 \xf0\x9f"),
		outputEvent(5, "stdout", "\x98"),
		outputEvent(6, "stdout", "\x80\n"),
		outputEvent(7, "stdout", "end \xe2\x82"),
		stepEvent(8, "test"),
		outputEvent(9, "stdout", "next\xff\n"),
		outputEvent(10, "stdout", "done\n"),
		lifecycleEvent(11, "run.completed"),
	)

	for size := int32(1); size <= int32(len(whole)); size++ {
		var read string
		var cursor int64
		pages, truncated := 0, false
		for more := true; more; pages++ {
			page, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run, AfterCursor: cursor, MaxBytes: size})
			if err != nil {
				t.Fatalf("max_bytes %d after cursor %d: %v", size, cursor, err)
			}
			if len(page.Output) > int(size) || joinedSteps(page) != page.Output {
				t.Fatalf("max_bytes %d after cursor %d: page = %v", size, cursor, page)
			}
			if page.HasMore && page.NextCursor <= cursor {
				t.Fatalf("max_bytes %d stays at cursor %d: page = %v", size, cursor, page)
			}
			read, cursor, more = read+page.Output, page.NextCursor, page.HasMore
			truncated = truncated || page.Truncated
		}
		if cursor != 11 || read != whole && !truncated || truncated && size >= roomy {
			t.Errorf("max_bytes %d gave %q over %d pages to cursor %d, truncated = %v, want %q", size, read, pages, cursor, truncated, whole)
		}
		if size == roomy && pages < 2 {
			t.Errorf("max_bytes %d gave %d page, so no page ends inside the text", size, pages)
		}
	}
}

func TestGetRunOutputCutsAPieceAfterItReplacesItsBytes(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner, run := startsARun(t, p)
	sendEvents(t, runner, run, outputEvent(1, "stdout", "a\xffb\xffc"), outputEvent(2, "stdout", "next\n"))

	for size, want := range map[int32]string{1: "a", 3: "a", 4: "a\uFFFD", 5: "a\uFFFDb", 8: "a\uFFFDb\uFFFD"} {
		page, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run, MaxBytes: size})
		if err != nil || page.Output != want || !page.Truncated || !page.HasMore || page.NextCursor != 1 {
			t.Errorf("max_bytes %d: page = %v, err = %v, want %q", size, page, err, want)
		}
	}
}

func TestGetRunOutputEndsACharacterWhereTheOtherStreamPrints(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner, run := startsARun(t, p)
	sendEvents(t, runner, run, outputEvent(1, "stdout", "caf\xc3"), outputEvent(2, "stderr", "warning\n"), outputEvent(3, "stdout", "\xa9\n"))

	const want = "caf\uFFFDwarning\n\uFFFD\n"
	if page, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run}); err != nil || page.Output != want {
		t.Fatalf("page = %v, err = %v, want %q", page, err, want)
	}
	first, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run, MaxBytes: 11})
	if err != nil || !first.HasMore || first.NextCursor != 1 {
		t.Fatalf("first page = %v, err = %v", first, err)
	}
	rest, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run, AfterCursor: first.NextCursor})
	if err != nil || first.Output+rest.Output != want {
		t.Fatalf("pages = %q and %q, err = %v, want %q", first.Output, rest.Output, err, want)
	}
}

func TestGetRunOutputKeepsACharacterWholeOverTwoReadsOfTheStore(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner, run := startsARun(t, p)
	var events []json.RawMessage
	for seq := int64(1); seq < runnerv1.MaxRunEventBatch; seq++ {
		events = append(events, outputEvent(seq, "stdout", "."))
	}
	sendEvents(t, runner, run, append(events, outputEvent(runnerv1.MaxRunEventBatch, "stdout", "\xc3"))...)
	sendEvents(t, runner, run, outputEvent(runnerv1.MaxRunEventBatch+1, "stdout", "\xa9"))

	want := strings.Repeat(".", runnerv1.MaxRunEventBatch-1) + "é"
	page, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run})
	if err != nil || page.Output != want || page.NextCursor != runnerv1.MaxRunEventBatch+1 || page.HasMore {
		t.Fatalf("page = %v, err = %v", page, err)
	}
}

const (
	runnerChunk = 32 << 10
	defaultPage = 32 << 10
	biggestPage = 128 << 10
)

func printsInChunks(t *testing.T, runner *planetest.Runner, run, printed string) (last int64) {
	t.Helper()
	events := []json.RawMessage{stepEvent(1, "build")}
	for chunk := range slices.Chunk([]byte(printed), runnerChunk) {
		events = append(events, outputEvent(int64(len(events)+1), "stdout", string(chunk)))
	}
	sendEvents(t, runner, run, events...)
	return int64(len(events))
}

func TestGetRunOutputLosesNoTextOnPagesOfTheDefaultSize(t *testing.T) {
	for name, test := range map[string]struct{ printed, want string }{
		"characters of three bytes": {strings.Repeat("€", 40_000), strings.Repeat("€", 40_000)},
		"characters of four bytes":  {strings.Repeat("😀\n", 24_000), strings.Repeat("😀\n", 24_000)},
		"Latin-1":                   {strings.Repeat("caf\xe9 ", 24_000), strings.Repeat("caf\uFFFD ", 24_000)},
		"each second byte not text": {strings.Repeat("\xffa", 60_000), strings.Repeat("\uFFFDa", 60_000)},
	} {
		t.Run(name, func(t *testing.T) {
			p := planetest.Start(t, planetest.Options{})
			runner, run := startsARun(t, p)
			last := printsInChunks(t, runner, run, test.printed)

			var read strings.Builder
			cursor := int64(1)
			for more := true; more; {
				page, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run, AfterCursor: cursor})
				if err != nil {
					t.Fatal(err)
				}
				if page.Truncated || joinedSteps(page) != page.Output || page.HasMore && page.NextCursor <= cursor {
					t.Fatalf("after cursor %d: %d bytes to cursor %d, truncated = %v", cursor, len(page.Output), page.NextCursor, page.Truncated)
				}
				if len(page.Output) > defaultPage && page.NextCursor != cursor+1 {
					t.Fatalf("after cursor %d: %d bytes of more than one event", cursor, len(page.Output))
				}
				read.WriteString(page.Output)
				cursor, more = page.NextCursor, page.HasMore
			}
			if read.String() != test.want || cursor != last {
				t.Fatalf("all pages gave %d bytes to cursor %d, want the %d bytes to cursor %d", read.Len(), cursor, len(test.want), last)
			}
		})
	}
}

func TestGetRunOutputTakesNoFurtherEventPastTheDefaultSize(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner, run := startsARun(t, p)
	full := strings.Repeat("a", runnerChunk)
	sendEvents(t, runner, run, outputEvent(1, "stdout", "short\n"), outputEvent(2, "stdout", full), outputEvent(3, "stdout", "end\n"))

	for cursor, want := range []string{"short\n", full, "end\n"} {
		page, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run, AfterCursor: int64(cursor)})
		if err != nil || page.Output != want || page.Truncated || page.NextCursor != int64(cursor+1) || page.HasMore != (cursor < 2) {
			t.Fatalf("after cursor %d: %d bytes to cursor %d, truncated = %v, has_more = %v, err = %v, want %d bytes", cursor, len(page.GetOutput()), page.GetNextCursor(), page.GetTruncated(), page.GetHasMore(), err, len(want))
		}
	}
}

func TestGetRunOutputCutsAnEventPastItsLimit(t *testing.T) {
	euros := strings.Repeat("€", runnerChunk)
	for name, test := range map[string]struct {
		events    []string
		after     int64
		maxBytes  int32
		want      string
		truncated bool
	}{
		"as long as the biggest page":   {[]string{strings.Repeat("a\xff", biggestPage/4)}, 0, 0, strings.Repeat("a\uFFFD", biggestPage/4), false},
		"longer than the biggest page":  {[]string{strings.Repeat("a\xff", biggestPage/4+1)}, 0, 0, strings.Repeat("a\uFFFD", biggestPage/4), true},
		"longer than the size asked":    {[]string{euros[:runnerChunk], euros[runnerChunk : 2*runnerChunk]}, 1, defaultPage, strings.Repeat("€", defaultPage/3), true},
		"longer than the default alone": {[]string{euros[:runnerChunk], euros[runnerChunk : 2*runnerChunk]}, 1, 0, strings.Repeat("€", defaultPage/3+1), false},
	} {
		t.Run(name, func(t *testing.T) {
			p := planetest.Start(t, planetest.Options{})
			runner, run := startsARun(t, p)
			var events []json.RawMessage
			for index, text := range append(test.events, "next\n") {
				events = append(events, outputEvent(int64(index+1), "stdout", text))
			}
			sendEvents(t, runner, run, events...)

			page, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run, AfterCursor: test.after, MaxBytes: test.maxBytes})
			if err != nil {
				t.Fatal(err)
			}
			if page.Output != test.want || page.Truncated != test.truncated || !page.HasMore || page.NextCursor != test.after+1 {
				t.Fatalf("%d bytes to cursor %d, truncated = %v, has_more = %v, want %d bytes to cursor %d, truncated = %v", len(page.Output), page.NextCursor, page.Truncated, page.HasMore, len(test.want), test.after+1, test.truncated)
			}
		})
	}
}

func TestGetRunOutputHasNoMoreAfterALongEventThatNothingPrintedFollows(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner, run := startsARun(t, p)
	sendEvents(t, runner, run, outputEvent(1, "stdout", strings.Repeat("a\xff", defaultPage/2)), lifecycleEvent(2, "run.completed"))

	page, err := outputOf(t, p, &tsunev1.GetRunOutputRequest{RunId: run})
	if err != nil || page.Output != strings.Repeat("a\uFFFD", defaultPage/2) || page.HasMore || page.Truncated || page.NextCursor != 2 {
		t.Fatalf("%d bytes to cursor %d, truncated = %v, has_more = %v, err = %v", len(page.GetOutput()), page.GetNextCursor(), page.GetTruncated(), page.GetHasMore(), err)
	}
}
