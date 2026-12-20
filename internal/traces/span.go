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

var ErrPermanent = errors.New("permanent trace failure")

type TraceID [16]byte

type SpanID [8]byte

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

// The control plane can name a step's span before the step runs, and a repeated
// export sends the same IDs.
func (t TraceID) SpanID(path ...string) SpanID {
	sum := sha256.Sum256(append(t[:len(t):len(t)], strings.Join(path, "/")...))
	return SpanID(sum[:len(SpanID{})])
}

func (t TraceID) StepSpan(run string, position int) SpanID {
	return t.SpanID(stepPath(run, position)...)
}

func stepPath(run string, position int) []string {
	return []string{"run", run, "step", strconv.Itoa(position)}
}

func TraceParent(trace TraceID, span SpanID) string {
	return "00-" + trace.String() + "-" + span.String() + "-01"
}

type Kind int

const (
	Internal Kind = iota
	Client
)

type StatusCode int

const (
	Unset StatusCode = iota
	Error
)

// The description of an Error is only the state, never the text of an error.
type Status struct {
	Code        StatusCode
	Description string
}

type Attr struct {
	Key   string
	value any
}

func String(key, value string) Attr { return Attr{key, value} }

func Int(key string, value int64) Attr { return Attr{key, value} }

func Bool(key string, value bool) Attr { return Attr{key, value} }

func (a Attr) Value() any { return a.value }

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
