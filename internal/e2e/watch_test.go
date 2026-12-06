package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
)

// A change to a real job reaches a client that watches it in under a second:
// the end of its run, which a real runner reports.
func TestAJobsChangeReachesAWatchingClientInUnderASecond(t *testing.T) {
	release := filepath.Join(t.TempDir(), "release")
	s := startWith(t, options{factory: func(t *testing.T, directory string) {
		step := fmt.Sprintf("until test -e %q; do sleep 0.1; done", release)
		writeFile(t, filepath.Join(directory, "pipelines", "held.yaml"), fmt.Sprintf("description: Test.\ntimeout: 1m\nsteps:\n  - name: held\n    run: '%s'\n", step), 0o600)
	}})
	created := s.createPromptJob(t, "watched-1", "held", "Wait for it")

	ctx, cancel := context.WithDeadline(t.Context(), waitDeadline(t))
	defer cancel()
	stream, err := s.jobClient().WatchJob(ctx, withToken(connect.NewRequest(&jidokav1.WatchJobRequest{JobId: created.Id}), s.token))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Receive() {
		t.Fatalf("the stream ended before its first message: %v", stream.Err())
	}

	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for stream.Receive() {
		message := stream.Msg()
		if message.Event == nil || message.Event.Type != "run.ended" {
			continue
		}
		if lag := time.Since(message.Event.At.AsTime()); lag > time.Second {
			t.Fatalf("run.ended reached the client %v after it was written, want under 1s", lag)
		}
		return
	}
	t.Fatalf("the stream ended before run.ended: %v", stream.Err())
}
