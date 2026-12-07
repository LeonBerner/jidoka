package runstore_test

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// printingStep is a step of a run and what it prints, in the order it prints it.
type printingStep struct {
	name   string
	chunks []string
}

// interleaved is a step that prints size bytes of numbered lines in chunks of
// about 4 KiB, on stdout and stderr in turn, as a runner reads them off its pipes.
func interleaved(name, line string, size int) printingStep {
	var all strings.Builder
	for i := 0; all.Len() < size; i++ {
		fmt.Fprintf(&all, "%s %06d\n", line, i)
	}
	text := all.String()[:size]
	step := printingStep{name: name}
	for len(text) > 0 {
		n := min(4<<10, len(text))
		step.chunks, text = append(step.chunks, text[:n]), text[n:]
	}
	return step
}

func (s printingStep) printed() string { return strings.Join(s.chunks, "") }

// ranAndEnded makes a run of job that prints steps and ends, and returns its ID.
func (f *fixture) ranAndEnded(job string, steps ...printingStep) string {
	f.t.Helper()
	id := f.running(job, "runner-1")
	var events []json.RawMessage
	add := func(event runnerv1.RunEvent) {
		event.Sequence, event.Time = int64(len(events)+1), "2026-09-01T00:00:00Z"
		body, _ := json.Marshal(event)
		events = append(events, body)
	}
	add(runnerv1.RunEvent{Type: "run.started", Message: "command=steps"})
	for _, step := range steps {
		add(runnerv1.RunEvent{Type: "step.started", Message: "name=" + step.name})
		add(runnerv1.RunEvent{Type: "process.started", Message: "pid=7"})
		for i, chunk := range step.chunks {
			stream := []string{"stdout", "stderr"}[i%2]
			add(runnerv1.RunEvent{Type: "process.output", Stream: stream, Encoding: "base64", Data: base64.StdEncoding.EncodeToString([]byte(chunk))})
		}
		add(runnerv1.RunEvent{Type: "run.completed", Message: "state=succeeded exit_code=0"})
	}
	for len(events) > 0 {
		batch := events[:min(runnerv1.MaxRunEventBatch, len(events))]
		if _, err := f.store.IngestEvents(f.t.Context(), id, batch); err != nil {
			f.t.Fatal(err)
		}
		events = events[len(batch):]
	}
	if err := f.finish(runstore.Completion{RunID: id, Status: runs.Succeeded}); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// events reads every event of a run, in order.
func (f *fixture) events(runID string) []runnerv1.RunEvent {
	f.t.Helper()
	var all []runnerv1.RunEvent
	for after := int64(0); ; {
		page, err := f.store.Events(f.t.Context(), runID, after)
		if err != nil {
			f.t.Fatal(err)
		}
		if len(page.Events) == 0 {
			return all
		}
		for _, raw := range page.Events {
			var event runnerv1.RunEvent
			if err := json.Unmarshal(raw, &event); err != nil {
				f.t.Fatal(err)
			}
			all = append(all, event)
		}
		after = page.Cursor
	}
}

// compact compacts the output of up to limit runs that ended a week ago or
// earlier, and keeps the protected jobs' runs.
func (f *fixture) compact(limit int, protected ...string) (took int, changed int64) {
	f.t.Helper()
	f.tx(func(tx *sql.Tx) (err error) {
		took, changed, err = f.store.CompactOutput(f.t.Context(), tx, runstore.Aged{Age: 7 * 24 * time.Hour, ProtectedJobs: protected}, limit)
		return err
	})
	return took, changed
}

// stepOutputs is the output events of each step, as a reader groups them: a
// step's events are the ones between its step.started and the next.
func stepOutputs(events []runnerv1.RunEvent) map[string][]runnerv1.RunEvent {
	steps := map[string][]runnerv1.RunEvent{}
	step := ""
	for _, event := range events {
		if name, ok := runstore.EventStepName(event); ok {
			step = name
		} else if event.Type == "process.output" {
			steps[step] = append(steps[step], event)
		}
	}
	return steps
}

func decoded(t *testing.T, event runnerv1.RunEvent) string {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(event.Data)
	if err != nil || event.Encoding != "base64" {
		t.Fatalf("event %d holds %q in %q: %v", event.Sequence, event.Data, event.Encoding, err)
	}
	return string(data)
}

// lifecycle is every event of a run but its output.
func lifecycle(events []runnerv1.RunEvent) []runnerv1.RunEvent {
	var kept []runnerv1.RunEvent
	for _, event := range events {
		if event.Type != "process.output" {
			kept = append(kept, event)
		}
	}
	return kept
}

func TestCompactingARunKeepsTheEndOfEachStepsOutput(t *testing.T) {
	f := open(t)
	f.now = time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	// plan prints 100 KiB in 25 events on stdout and stderr in turn, build 30 KiB
	// of mostly three-byte runes in one event, so the cut can fall inside a rune,
	// check 6 KiB in two events and lint one short event.
	plan := interleaved("plan", "planning the change, line", 100<<10)
	build := printingStep{name: "build", chunks: []string{strings.Repeat("日本語のビルド\n", 1400)}}
	check := interleaved("check", "checking", 6<<10)
	lint := printingStep{name: "lint", chunks: []string{"lint: ok\n"}}
	steps := []printingStep{plan, build, check, lint}
	id := f.ranAndEnded("old", steps...)
	before := f.events(id)

	f.now = f.now.Add(8 * 24 * time.Hour)
	if took, changed := f.compact(10); took != 1 || changed != 1 {
		t.Fatalf("compacted = (%d, %d), want the one old run", took, changed)
	}

	after := f.events(id)
	if got, want := lifecycle(after), lifecycle(before); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("lifecycle after compaction = %+v\nwant %+v", got, want)
	}
	outputs := stepOutputs(after)
	for _, step := range steps {
		events := outputs[step.name]
		if len(events) != 1 {
			t.Fatalf("%s has %d output events, want 1", step.name, len(events))
		}
		text, printed := decoded(t, events[0]), step.printed()
		if len(text) > runstore.CompactedOutputBytes {
			t.Fatalf("%s keeps %d bytes, more than %d", step.name, len(text), runstore.CompactedOutputBytes)
		}
		if len(printed) <= runstore.CompactedOutputBytes {
			if text != printed {
				t.Fatalf("%s kept %q, want all it printed", step.name, text)
			}
			continue
		}
		marker, tail, _ := strings.Cut(text, "\n")
		marker += "\n"
		if !strings.HasSuffix(printed, tail) || !utf8.ValidString(tail) || len(tail) < 15<<10 {
			t.Fatalf("%s kept a tail of %d bytes that is not the valid end of its output", step.name, len(tail))
		}
		dropped := len(printed) - len(tail)
		if want := fmt.Sprintf("[%.1f KiB of earlier output dropped after 7 days]\n", float64(dropped)/1024); marker != want {
			t.Fatalf("%s marker = %q, want %q", step.name, marker, want)
		}
	}
	// lint printed one short event, which is compact already.
	if got, want := outputs["lint"][0], stepOutputs(before)["lint"][0]; got != want {
		t.Fatalf("lint's output = %+v, want it untouched: %+v", got, want)
	}

	// The run is not taken again, and compacting it again would change nothing.
	if took, changed := f.compact(10); took != 0 || changed != 0 {
		t.Fatalf("second compaction = (%d, %d), want nothing", took, changed)
	}
	if _, err := databasetest.SQL(f.db).ExecContext(t.Context(), `UPDATE runs SET output_compacted = 0 WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if took, changed := f.compact(10); took != 1 || changed != 0 || fmt.Sprint(f.events(id)) != fmt.Sprint(after) {
		t.Fatalf("compacting a compacted run = (%d, %d), want it unchanged", took, changed)
	}
}

func TestCompactingLeavesProtectedBusyAndRecentRunsAlone(t *testing.T) {
	f := open(t)
	long := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	f.now = long
	noisy := interleaved("plan", "planning", 64<<10)
	first := f.ranAndEnded("old", noisy)
	second := f.ranAndEnded("old-too", noisy)
	protected := f.ranAndEnded("protected", noisy)
	busy := f.ranAndEnded("busy", noisy)
	f.now = long.Add(10 * 24 * time.Hour)
	f.running("busy", "runner-1")
	recent := f.ranAndEnded("recent", noisy)
	kept := map[string][]runnerv1.RunEvent{}
	for _, id := range []string{protected, busy, recent} {
		kept[id] = f.events(id)
	}

	// A batch of one takes the oldest run, the next batch the other, and then
	// none is left.
	for i, want := range []int{1, 1, 0} {
		if took, _ := f.compact(1, "protected"); took != want {
			t.Fatalf("batch %d took %d runs, want %d", i, took, want)
		}
	}
	for _, id := range []string{first, second} {
		if n := len(stepOutputs(f.events(id))["plan"]); n != 1 {
			t.Fatalf("old run %s has %d output events, want 1", id, n)
		}
	}
	for id, events := range kept {
		if fmt.Sprint(f.events(id)) != fmt.Sprint(events) {
			t.Fatalf("run %s changed", id)
		}
	}
}
