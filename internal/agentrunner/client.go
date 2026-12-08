package agentrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const (
	maxResponseBytes       = 32 << 20
	defaultRequestTimeout  = 15 * time.Second
	completeRequestTimeout = 90 * time.Second
)

// link carries a daemon's messages to the control plane and the answers back.
// A Cancel in any answer goes to the stop function the link was made with.
type link interface {
	// next asks for a run for one free slot and waits for it. It returns nil
	// when none came while it waited, and the slot asks again.
	next(ctx context.Context) (*runnerv1.RunRequest, error)
	// heartbeat renews the lease of a run.
	heartbeat(ctx context.Context, runID string) error
	// sendEvents sends a run's next events and returns the sequence of the last
	// event the control plane has stored.
	sendEvents(ctx context.Context, runID string, events []json.RawMessage) (int64, error)
	// complete reports the end of a run.
	complete(ctx context.Context, completion runnerv1.Completion) error
}

// Client reaches the runner protocol of one control plane with a runner's
// token.
type Client struct {
	base     string
	exchange *connect.Client[runnerv1.ExchangeRequest, runnerv1.ExchangeResponse]
	refresh  *connect.Client[runnerv1.RefreshTokenRequest, runnerv1.RefreshedToken]
}

func NewClient(base, token string) *Client {
	base = strings.TrimRight(base, "/")
	unary := &http.Client{Transport: bearer{token: token, next: http.DefaultTransport}}
	options := []connect.ClientOption{connect.WithCodec(runnerv1.Codec{}), connect.WithReadMaxBytes(maxResponseBytes)}
	return &Client{
		base:     base,
		exchange: connect.NewClient[runnerv1.ExchangeRequest, runnerv1.ExchangeResponse](unary, base+"/api"+runnerv1.ExchangeProcedure, options...),
		refresh:  connect.NewClient[runnerv1.RefreshTokenRequest, runnerv1.RefreshedToken](unary, base+"/api"+runnerv1.RefreshTokenProcedure, options...),
	}
}

// refreshToken asks for a new forge token for a run this runner holds.
func (c *Client) refreshToken(ctx context.Context, runID string) (string, error) {
	response, err := c.refresh.CallUnary(ctx, connect.NewRequest(&runnerv1.RefreshTokenRequest{RunID: runID}))
	if err != nil {
		return "", err
	}
	return response.Msg.Token, nil
}

// bearer sends the runner's token with every request.
type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	request.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(request)
}

// refusal is an Ack that says the control plane did not record what it
// answers.
type refusal struct{ ack runnerv1.Ack }

func (r *refusal) Error() string {
	return fmt.Sprintf("the control plane refused the %s of run %s: %s", r.ack.Of, r.ack.RunID, r.ack.Error)
}

// acknowledged returns an Ack, or its refusal.
func acknowledged(ack runnerv1.Ack) (runnerv1.Ack, error) {
	if ack.Error != "" {
		return ack, &refusal{ack}
	}
	return ack, nil
}

// retryable reports whether a call may succeed later: the control plane was
// out of reach, timed out or failed on its side, or refused a message it said
// may succeed if sent again.
func retryable(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var refused *refusal
	if errors.As(err, &refused) {
		return refused.ack.Retry
	}
	var failure *connect.Error
	if !errors.As(err, &failure) {
		return false
	}
	switch failure.Code() {
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded, connect.CodeResourceExhausted, connect.CodeAborted, connect.CodeInternal, connect.CodeUnknown:
		return true
	}
	return false
}

// rejectedToken reports whether the control plane refused the runner's token.
func rejectedToken(err error) bool {
	return connect.CodeOf(err) == connect.CodeUnauthenticated
}
