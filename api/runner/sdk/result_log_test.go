package sdk

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

func TestTheLogTellsARefusalAfterABreakFromALostResult(t *testing.T) {
	const calm, failed = "took the result then, or it ended the run before and the result is lost", "report run " + fixtureRun
	for name, test := range map[string]struct {
		first   string
		refusal string
		says    string
		hides   string
	}{
		"not active after a break":            {"break", runnerv1.RunNotActive, calm, failed},
		"not active at once":                  {"", runnerv1.RunNotActive, failed, calm},
		"not active after a refusal to retry": {"refuse", runnerv1.RunNotActive, failed, calm},
		"not valid after a break":             {"break", "invalid completion", failed, calm},
	} {
		for transport := range transports {
			t.Run(name+", "+transport, func(t *testing.T) {
				plane := newFakeControlPlane(fixtureRun, secondRun)
				var tries atomic.Int64
				plane.complete = func(ctx context.Context, completion runnerv1.Completion) runnerv1.Ack {
					ack := runnerv1.Ack{RunID: completion.RunID, Of: runnerv1.AckCompletion}
					switch first := tries.Add(1) == 1; {
					case completion.RunID == secondRun:
						return plane.record(completion)
					case first && test.first == "break":
						breakConnection(ctx)
					case first && test.first == "refuse":
						ack.Error, ack.Retry = "database is locked", true
					default:
						ack.Error = test.refusal
					}
					return ack
				}
				daemon := quietDaemon(t, serveBreaking(t, transport, plane).URL, executorFunc(succeed))
				log := &lockedBuffer{}
				daemon.log = log
				run(t, daemon)

				waitDone(t, plane)
				if said := log.String(); !strings.Contains(said, test.says) || strings.Contains(said, test.hides) {
					t.Errorf("the log is %q, want %q and not %q", said, test.says, test.hides)
				}
			})
		}
	}
}

type unreachedThenOver struct {
	eventSink
	tries atomic.Int64
}

func (u *unreachedThenOver) complete(_ context.Context, completion runnerv1.Completion) error {
	if u.tries.Add(1) == 1 {
		return connect.NewError(connect.CodeUnavailable, errors.New("connection refused"))
	}
	return &refusal{runnerv1.Ack{RunID: completion.RunID, Of: runnerv1.AckCompletion, Error: runnerv1.RunNotActive}}
}

func TestTheLogSaysThatAResultThatNeverLeftCanBeLost(t *testing.T) {
	daemon := quietDaemon(t, "http://127.0.0.1:1", executorFunc(succeed))
	log := &lockedBuffer{}
	daemon.log, daemon.link = log, &unreachedThenOver{}
	if err := daemon.report(t.Context(), daemon.spool(fixtureRun), runnerv1.Completion{RunID: fixtureRun}); err != nil {
		t.Fatal(err)
	}
	if said := log.String(); !strings.Contains(said, "the result is lost") || !strings.Contains(said, fixtureRun) {
		t.Errorf("the log is %q, want the run and that its result can be lost", said)
	}
}
