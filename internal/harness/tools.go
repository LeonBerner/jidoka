package harness

import (
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// toolLog collects an agent's tool calls for its trace: names and times, and
// whether a call failed. It never sees a tool's input, output or error text.
// A call opens when the formatter sees it start and closes when the formatter
// sees its result, paired by the harness's id for the call.
type toolLog struct {
	now     func() time.Time
	calls   []runnerv1.ToolCall
	open    map[string]int
	dropped int
}

func newToolLog(now func() time.Time) *toolLog {
	return &toolLog{now: now, open: map[string]int{}}
}

// begin records a call that started. A call past the cap is only counted, and
// its result is ignored.
func (l *toolLog) begin(id, name string) {
	if _, ok := l.open[id]; ok {
		return
	}
	if len(l.calls) >= runnerv1.MaxToolCalls {
		l.dropped++
		l.open[id] = -1
		return
	}
	l.open[id] = len(l.calls)
	l.calls = append(l.calls, runnerv1.ToolCall{Name: name, StartedAt: l.now().UTC()})
}

// end records the result of the call id. It reports whether it knew the call.
func (l *toolLog) end(id string, failed bool) bool {
	at, ok := l.open[id]
	if !ok {
		return false
	}
	delete(l.open, id)
	if at >= 0 {
		l.calls[at].EndedAt = l.now().UTC()
		l.calls[at].Failed = failed
	}
	return true
}

// instant records a call the formatter saw only once, such as one that is
// reported when it is done.
func (l *toolLog) instant(name string, failed bool) {
	if len(l.calls) >= runnerv1.MaxToolCalls {
		l.dropped++
		return
	}
	at := l.now().UTC()
	l.calls = append(l.calls, runnerv1.ToolCall{Name: name, StartedAt: at, EndedAt: at, Failed: failed})
}

// into puts the calls on usage, making the usage when the agent reported none.
func (l *toolLog) into(usage *Usage) *Usage {
	if len(l.calls) == 0 && l.dropped == 0 {
		return usage
	}
	if usage == nil {
		usage = &Usage{}
	}
	usage.Tools, usage.ToolsDropped = l.calls, l.dropped
	return usage
}

func tokens(n int64) *int64 { return &n }
