package runnerv1

import (
	"encoding/json"
	"time"
)

// The runner protocol is one Connect service. A runner calls it with its
// bearer token, and every message is JSON. docs/runner-protocol.md is its spec.
const (
	// ServicePath prefixes every procedure. The control plane serves it
	// under /api, as it does the public API. Its number is the revision of
	// the protocol, so two revisions never exchange a run.
	ServicePath = "/tsune.runner.v2.RunnerProtocol/"
	// ReplacedServicePath only answers that the runner is too old.
	ReplacedServicePath      = "/tsune.runner.v1.RunnerProtocol/"
	ReplacedConnectProcedure = ReplacedServicePath + "Connect"
	// ConnectProcedure is the bidirectional stream: RunnerMessage up,
	// ControlMessage down. It needs HTTP/2.
	ConnectProcedure = ServicePath + "Connect"
	// ExchangeProcedure is the long-poll fallback for a network that cannot
	// hold a stream: one ExchangeRequest, one ExchangeResponse.
	ExchangeProcedure = ServicePath + "Exchange"
	// RefreshTokenProcedure gives a running step a new forge token:
	// RefreshTokenRequest in, RefreshedToken out.
	RefreshTokenProcedure = ServicePath + "RefreshToken"
)

// MaxExchangeWait caps ExchangeRequest.WaitMillis, so a long poll ends well
// inside the request timeouts of proxies.
const MaxExchangeWait = 25 * time.Second

// Hello says what a runner is and what it can run. It opens every stream and
// heads every exchange.
type Hello struct {
	// Harnesses is "steps" and, when Probed, every agent harness the runner
	// found installed, such as "claude".
	Harnesses []string `json:"harnesses"`
	// Labels are optional host tags configured on this runner (such as macos or gpu).
	Labels []string `json:"labels,omitempty"`
	// Isolation is how strongly the runner keeps a run from its host. The
	// control plane gives it only jobs whose pipeline needs no more.
	Isolation Isolation `json:"isolation"`
	// Probed says the runner looked for its harnesses. The control plane then
	// gives it only jobs whose agents it can run. A runner that did not look,
	// such as a Kubernetes runner, takes any job.
	Probed bool   `json:"probed,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Slots  int    `json:"slots,omitempty"`
	// WarmWorkspaces says the runner keeps warm workspaces. The control plane
	// sets RunRequest.Warm only for a runner that does.
	WarmWorkspaces bool `json:"warm_workspaces,omitempty"`
}

// RunnerMessage is one message from a runner. Exactly one field is set.
type RunnerMessage struct {
	// Hello is the first message on a stream, and only there.
	Hello *Hello `json:"hello,omitempty"`
	// Ready says one slot is free and asks for one run. The control plane
	// answers each Ready with at most one ControlMessage.Run, whenever a run
	// the runner can take is queued. Readies do not outlive their stream.
	Ready *Ready `json:"ready,omitempty"`
	// Heartbeat renews the lease of a run the runner holds.
	Heartbeat *Heartbeat `json:"heartbeat,omitempty"`
	// Events sends a run's next events. The control plane answers with an Ack.
	Events *Events `json:"events,omitempty"`
	// Completion ends a run. The control plane answers with an Ack.
	Completion *Completion `json:"completion,omitempty"`
}

type Ready struct{}

// Heartbeat renews a run's lease. A cancelled run is answered with a Cancel.
type Heartbeat struct {
	RunID string `json:"run_id"`
}

// Events are a run's events in sequence order, at most MaxRunEventBatch of
// them and MaxRunEventBatchBytes in all. Each is a RunEvent.
type Events struct {
	RunID  string            `json:"run_id"`
	Events []json.RawMessage `json:"events"`
}

// ControlMessage is one message from the control plane. Exactly one field is set.
type ControlMessage struct {
	// Welcome answers a stream's Hello, so the runner knows the stream holds.
	Welcome *Welcome `json:"welcome,omitempty"`
	// Run gives the runner a run, for one of its Readies.
	Run *RunRequest `json:"run,omitempty"`
	// Cancel tells the runner to stop a run: it was cancelled, or the control
	// plane no longer has it as the runner's. The runner still reports it.
	Cancel *Cancel `json:"cancel,omitempty"`
	// Ack answers Events or a Completion.
	Ack *Ack `json:"ack,omitempty"`
}

type Welcome struct{}

type Cancel struct {
	RunID string `json:"run_id"`
}

type AckOf string

const (
	AckEvents     AckOf = "events"
	AckCompletion AckOf = "completion"
)

// RunNotActive is the Error of an Ack for a run that already ended. A Completion that the control plane
// recorded before gets it too.
const RunNotActive = "run is not active"

// Ack answers one Events or Completion message of a run. Error is empty when
// the control plane recorded it. Retry says a failed one may succeed if sent
// again, and is false when sending it again cannot help.
type Ack struct {
	RunID string `json:"run_id"`
	Of    AckOf  `json:"of"`
	// Cursor is the sequence of the last event the run stored, for
	// AckEvents. The runner sends only events after it.
	Cursor int64  `json:"cursor,omitempty"`
	Error  string `json:"error,omitempty"`
	Retry  bool   `json:"retry,omitempty"`
}

// ExchangeRequest is the fallback's call: the runner's Hello and the messages
// it has to send. When they include a Ready and no run is queued for the
// runner, the control plane holds the call up to WaitMillis. MaxExchangeWait
// caps that wait. The control plane answers as soon as a run is queued.
type ExchangeRequest struct {
	Hello      Hello           `json:"hello"`
	Messages   []RunnerMessage `json:"messages"`
	WaitMillis int64           `json:"wait_millis,omitempty"`
}

// ExchangeResponse holds the control plane's answers to an ExchangeRequest.
// It has these:
//   - a Run for each Ready it could fill
//   - a Cancel for a heartbeat whose run stops
//   - an Ack for each Events and Completion
type ExchangeResponse struct {
	Messages []ControlMessage `json:"messages"`
}

// RefreshTokenRequest asks for a new forge token for a run the runner holds.
type RefreshTokenRequest struct {
	RunID string `json:"run_id"`
}

// Codec is the runner protocol's Connect codec: encoding/json over the types
// in this package. Both sides pass it with connect.WithCodec.
type Codec struct{}

func (Codec) Name() string                             { return "json" }
func (Codec) Marshal(message any) ([]byte, error)      { return json.Marshal(message) }
func (Codec) Unmarshal(body []byte, message any) error { return json.Unmarshal(body, message) }
