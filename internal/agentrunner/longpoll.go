package agentrunner

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// longPoll is the link for a network that cannot hold a stream, such as one
// behind a proxy that speaks only HTTP/1.1: every message is its own exchange,
// and a slot that is ready waits in one until a run comes.
type longPoll struct {
	client *Client
	hello  runnerv1.Hello
	stop   func(runID string)
	// timeout bounds an exchange beyond the time the control plane holds it.
	timeout time.Duration
}

func (p *longPoll) next(ctx context.Context) (*runnerv1.RunRequest, error) {
	call, cancel := context.WithTimeout(ctx, runnerv1.MaxExchangeWait+p.timeout)
	defer cancel()
	answers, err := p.exchange(call, runnerv1.MaxExchangeWait, runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}})
	if err != nil {
		return nil, err
	}
	for _, answer := range answers {
		if answer.Run != nil {
			return answer.Run, nil
		}
	}
	return nil, nil
}

func (p *longPoll) heartbeat(ctx context.Context, runID string) error {
	_, err := p.exchange(ctx, 0, runnerv1.RunnerMessage{Heartbeat: &runnerv1.Heartbeat{RunID: runID}})
	return err
}

func (p *longPoll) sendEvents(ctx context.Context, runID string, events []json.RawMessage) (int64, error) {
	ack, err := p.ack(ctx, runID, runnerv1.AckEvents, runnerv1.RunnerMessage{Events: &runnerv1.Events{RunID: runID, Events: events}})
	return ack.Cursor, err
}

func (p *longPoll) complete(ctx context.Context, completion runnerv1.Completion) error {
	_, err := p.ack(ctx, completion.RunID, runnerv1.AckCompletion, runnerv1.RunnerMessage{Completion: &completion})
	return err
}

// ack sends a message the control plane answers with an Ack, and returns it.
func (p *longPoll) ack(ctx context.Context, runID string, of runnerv1.AckOf, message runnerv1.RunnerMessage) (runnerv1.Ack, error) {
	answers, err := p.exchange(ctx, 0, message)
	if err != nil {
		return runnerv1.Ack{}, err
	}
	for _, answer := range answers {
		if answer.Ack != nil && answer.Ack.RunID == runID && answer.Ack.Of == of {
			return acknowledged(*answer.Ack)
		}
	}
	return runnerv1.Ack{}, fmt.Errorf("the control plane did not acknowledge the %s of run %s", of, runID)
}

// exchange sends messages with the runner's hello, and lets the control plane
// hold the call up to wait for a run. It hands each Cancel in the answers to
// stop.
func (p *longPoll) exchange(ctx context.Context, wait time.Duration, messages ...runnerv1.RunnerMessage) ([]runnerv1.ControlMessage, error) {
	response, err := p.client.exchange.CallUnary(ctx, connect.NewRequest(&runnerv1.ExchangeRequest{Hello: p.hello, Messages: messages, WaitMillis: wait.Milliseconds()}))
	if err != nil {
		return nil, err
	}
	for _, answer := range response.Msg.Messages {
		if answer.Cancel != nil {
			p.stop(answer.Cancel.RunID)
		}
	}
	return response.Msg.Messages, nil
}
