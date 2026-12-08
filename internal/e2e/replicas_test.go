package e2e

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// A client that watches a job on any API process hears each of its events in
// under a second, whichever process wrote it: the runner's process, the
// scheduler, or another API process. It runs when apiReplicasEnv runs more than
// one API process.
func TestEveryAPIProcessStreamsEveryEventOfAJob(t *testing.T) {
	release := filepath.Join(t.TempDir(), "release")
	s := startWith(t, options{factory: func(t *testing.T, directory string) {
		step := fmt.Sprintf("until test -e %q; do sleep 0.1; done", release)
		writeFile(t, filepath.Join(directory, "pipelines", "held.yaml"), fmt.Sprintf("description: Test.\ntimeout: 1m\nsteps:\n  - name: held\n    run: '%s'\n", step), 0o600)
	}})
	if len(s.replicas) < 2 {
		t.Skipf("set %s to run more than one API process", apiReplicasEnv)
	}
	created := s.createPromptJob(t, "replicated-1", "held", "Wait for it")
	ctx, cancel := context.WithDeadline(t.Context(), waitDeadline(t))
	defer cancel()
	streams := make([]*connect.ServerStreamForClient[jidokav1.WatchJobResponse], len(s.replicas))
	for i, replica := range s.replicas {
		client := jidokav1connect.NewJobServiceClient(http.DefaultClient, "http://"+replica+"/api")
		stream, err := client.WatchJob(ctx, withToken(connect.NewRequest(&jidokav1.WatchJobRequest{JobId: created.Id}), s.token))
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		if !stream.Receive() {
			t.Fatalf("the stream on %s ended before its first message: %v", replica, stream.Err())
		}
		streams[i] = stream
	}
	eventually(t, "the runner to start the held step", func() bool {
		history, err := s.runs.ForJob(t.Context(), created.Id)
		return err == nil && len(history) == 1 && history[0].StartedAt != nil
	})
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	heard := make([][]string, len(streams))
	for i, stream := range streams {
		for stream.Receive() {
			message := stream.Msg()
			if message.Event == nil {
				continue
			}
			heard[i] = append(heard[i], fmt.Sprintf("%d %s", message.Event.Seq, message.Event.Type))
			if message.Event.Type != "run.ended" {
				continue
			}
			if lag := time.Since(message.Event.At.AsTime()); lag > time.Second {
				t.Fatalf("run.ended reached the client of %s %v after it was written, want under 1s", s.replicas[i], lag)
			}
			break
		}
		if err := stream.Err(); err != nil {
			t.Fatalf("the stream on %s ended before run.ended: %v", s.replicas[i], err)
		}
	}
	for i := range heard[1:] {
		if fmt.Sprint(heard[i+1]) != fmt.Sprint(heard[0]) {
			t.Fatalf("the client of %s heard %v, and the client of %s heard %v", s.replicas[i+1], heard[i+1], s.replicas[0], heard[0])
		}
	}
}

// The limit on attempts to sign in from one address holds however many API
// processes the attempts are spread across.
func TestTheSignInLimitHoldsAcrossTheAPIProcesses(t *testing.T) {
	s := startWith(t, options{claude: claudeScript})
	client := jidokav1connect.NewIdentityServiceClient(http.DefaultClient, "http://"+s.address+"/api")
	signIn := func() error {
		_, err := client.SignIn(t.Context(), connect.NewRequest(&jidokav1.SignInRequest{Token: "mjv_wrong"}))
		return err
	}
	for attempt := range identity.DefaultSignInAttempts {
		if err := signIn(); connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Fatalf("attempt %d = %v, want unauthenticated", attempt+1, err)
		}
	}
	if err := signIn(); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("an attempt over the limit = %v, want resource_exhausted", err)
	}
}
