package harness

import (
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// toolLog never keeps a tool's input, output or error text, only their hashes
// while the agent runs.
type toolLog struct {
	now     func() time.Time
	calls   []runnerv1.ToolCall
	open    map[string]openCall
	dropped int
	repeats repeats
	notes   []string
}

type openCall struct {
	at   int
	name string
	call digest
}

func newToolLog(now func() time.Time) *toolLog {
	return &toolLog{now: now, open: map[string]openCall{}, repeats: newRepeats()}
}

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

func (l *toolLog) setInput(id string, input any) {
	if call, ok := l.open[id]; ok {
		call.call = callDigest(call.name, input)
		l.open[id] = call
	}
}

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

func (l *toolLog) takeNotes() []string {
	notes := l.notes
	l.notes = nil
	return notes
}

func (l *toolLog) noting(handle func(line string) ([]string, bool)) func(line string) ([]string, bool) {
	return func(line string) ([]string, bool) {
		out, known := handle(line)
		if known {
			out = append(out, l.takeNotes()...)
		}
		return out, known
	}
}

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
