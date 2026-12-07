// Package traces turns what Jidoka stored about a job into OpenTelemetry spans and sends
// them to an OTLP/HTTP collector (ADR 0011). The builders are pure: they take plain facts
// and return spans, so the same facts always give the same trace and the same IDs.
package traces

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ErrPermanent marks a trace row that no later attempt can send, such as one for a job or run
// that is gone, or spans a collector refuses for good. The engine's outbox drops the row
// instead of retrying it.
var ErrPermanent = errors.New("permanent trace failure")

// TraceID names a job's trace. It is 16 random bytes that the jobs store makes when it
// creates a job.
type TraceID [16]byte

// SpanID names one span in a trace. Jidoka derives it from the trace and the span's place
// in it (see TraceID.SpanID), so it is never random.
type SpanID [8]byte

// ParseTraceID reads the 32 hex digits a job stores. An all-zero ID is not a trace ID.
func ParseTraceID(text string) (TraceID, error) {
	var id TraceID
	if len(text) != hex.EncodedLen(len(id)) {
		return TraceID{}, fmt.Errorf("a trace ID has %d hex digits, not %d", hex.EncodedLen(len(id)), len(text))
	}
	if _, err := hex.Decode(id[:], []byte(text)); err != nil {
		return TraceID{}, fmt.Errorf("a trace ID is hex: %w", err)
	}
	if id == (TraceID{}) {
		return TraceID{}, errors.New("a trace ID is not all zeros")
	}
	return id, nil
}

func (t TraceID) String() string { return hex.EncodeToString(t[:]) }
func (s SpanID) String() string  { return hex.EncodeToString(s[:]) }

// SpanID is the first 8 bytes of SHA-256 over the trace ID and the span's path, such as
// ("run", "r_1", "step", "2"). The control plane can name a step's span before the step
// runs, and a repeated export sends the same IDs.
func (t TraceID) SpanID(path ...string) SpanID {
	sum := sha256.Sum256(append(t[:len(t):len(t)], strings.Join(path, "/")...))
	return SpanID(sum[:len(SpanID{})])
}

// StepSpan is the span of the step at position in the run's pipeline. It is the one span
// whose ID the control plane needs before the run reports.
func (t TraceID) StepSpan(run string, position int) SpanID {
	return t.SpanID(stepPath(run, position)...)
}

// stepPath is the path of a step's span, which the spans under it extend.
func stepPath(run string, position int) []string {
	return []string{"run", run, "step", strconv.Itoa(position)}
}

// TraceParent is the W3C traceparent of a span: what a process that traces itself reads
// from TRACEPARENT to join the trace under that span.
func TraceParent(trace TraceID, span SpanID) string {
	return "00-" + trace.String() + "-" + span.String() + "-01"
}

// Kind is how a span relates to the work around it.
type Kind int

const (
	// Internal is work inside Jidoka's own trace. It is the zero value.
	Internal Kind = iota
	// Client is a call to an agent program that talks to a model.
	Client
)

// StatusCode is how a span ended.
type StatusCode int

const (
	Unset StatusCode = iota
	Error
)

// Status is how a span ended. The description of an Error is only the state, such as
// "failed", never the text of an error.
type Status struct {
	Code        StatusCode
	Description string
}

// Attr is one span attribute. Build it with String, Int or Bool, so a value is always one
// of the types OTLP carries.
type Attr struct {
	Key   string
	value any
}

// String is a text attribute.
func String(key, value string) Attr { return Attr{key, value} }

// Int is an integer attribute.
func Int(key string, value int64) Attr { return Attr{key, value} }

// Bool is a true or false attribute.
func Bool(key string, value bool) Attr { return Attr{key, value} }

// Value is a string, an int64 or a bool.
func (a Attr) Value() any { return a.value }

// Span is one span of a job's trace, as it will be exported. A span with a zero Parent is
// the trace's root.
type Span struct {
	Trace  TraceID
	ID     SpanID
	Parent SpanID
	Name   string
	Kind   Kind
	Start  time.Time
	End    time.Time
	Attrs  []Attr
	Status Status
}
