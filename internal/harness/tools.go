package harness

import (
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// toolLog collects an agent's tool calls for its trace: names and times, and
// whether a call failed. It never keeps a tool's input, output or error text:
// it hashes them to find repeated calls (repeats.go), and keeps the hashes
// only while the agent runs. A call opens when the formatter sees it start
// and closes when the formatter sees its result, paired by the harness's id
// for the call.
type toolLog struct {
	now     func() time.Time
	calls   []runnerv1.ToolCall
	open    map[string]openCall
	dropped int
	repeats repeats
	// notes are the lines the formatter still has to write for the calls
	// that ended: a repeat found or grown.
	notes []string
}

// openCall is a call that started. at is its place in calls, or -1 for a call
// past the cap.
type openCall struct {
	at   int
	name string
	call digest
}

func newToolLog(now func() time.Time) *toolLog {
	return &toolLog{now: now, open: map[string]openCall{}, repeats: newRepeats()}
}

// begin records a call that started, with its input. A call past the cap is
// only counted, and only its repeats are found.
func (l *toolLog) begin(id, name string, input any) {
	if _, ok := l.open[id]; ok {
		return
	}
	if len(l.calls) >= runnerv1.MaxToolCalls {
		l.dropped++
		l.open[id] = openCall{at: -1, name: name, call: callDigest(name, input)}
		return
	}
	l.open[id] = openCall{at: len(l.calls), name: name, call: callDigest(name, input)}
	l.calls = append(l.calls, runnerv1.ToolCall{Name: name, StartedAt: l.now().UTC()})
}

// setInput gives an open call the input the harness sent after its start.
func (l *toolLog) setInput(id string, input any) {
	if call, ok := l.open[id]; ok {
		call.call = callDigest(call.name, input)
		l.open[id] = call
	}
}

// end reports whether it knew the call. result is nil when the harness's
// stream does not carry the call's result, and then the call counts towards
// no repeat.
func (l *toolLog) end(id string, failed bool, result any) bool {
	call, ok := l.open[id]
	if !ok {
		return false
	}
	delete(l.open, id)
	if call.at >= 0 {
		l.calls[call.at].EndedAt = l.now().UTC()
		l.calls[call.at].Failed = failed
	}
	l.repeat(call.name, call.call, failed, result)
	return true
}

// instant records a call the formatter saw only once, such as one that is
// reported when it is done.
func (l *toolLog) instant(name string, failed bool, input, result any) {
	l.repeat(name, callDigest(name, input), failed, result)
	if len(l.calls) >= runnerv1.MaxToolCalls {
		l.dropped++
		return
	}
	at := l.now().UTC()
	l.calls = append(l.calls, runnerv1.ToolCall{Name: name, StartedAt: at, EndedAt: at, Failed: failed})
}

func (l *toolLog) repeat(name string, call digest, failed bool, result any) {
	if result == nil {
		return
	}
	if line := l.repeats.observe(name, call, failed, result); line != "" {
		l.notes = append(l.notes, line)
	}
}

// takeNotes returns the lines to write for the calls that ended since it was
// last called.
func (l *toolLog) takeNotes() []string {
	notes := l.notes
	l.notes = nil
	return notes
}

// noting adds the notes of the calls a line ended to the lines the formatter
// writes for it.
func (l *toolLog) noting(handle func(line string) ([]string, bool)) func(line string) ([]string, bool) {
	return func(line string) ([]string, bool) {
		out, known := handle(line)
		if known {
			out = append(out, l.takeNotes()...)
		}
		return out, known
	}
}

// usage is nil when the agent reported none, and into then makes one.
func (l *toolLog) into(usage *Usage) *Usage {
	if len(l.calls) == 0 && l.dropped == 0 {
		return usage
	}
	if usage == nil {
		usage = &Usage{}
	}
	usage.Tools, usage.ToolsDropped = l.calls, l.dropped
	usage.Repeats = l.repeats.found
	return usage
}

func tokens(n int64) *int64 { return &n }
