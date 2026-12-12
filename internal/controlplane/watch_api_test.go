package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
)

// heard is one message a watch's client received, and when.
type heard struct {
	at        time.Duration // since the stream opened
	jobID     string
	heartbeat bool
}

func (h heard) String() string {
	if h.heartbeat {
		return fmt.Sprintf("%v heartbeat", h.at)
	}
	return fmt.Sprintf("%v %q", h.at, h.jobID)
}

// watchClient is the client's end of a WatchJobs stream.
type watchClient struct {
	opened time.Time
	heard  chan heard
}

func (c *watchClient) Send(message *jidokav1.WatchJobsResponse) error {
	c.heard <- heard{at: time.Since(c.opened), jobID: message.JobId, heartbeat: message.Heartbeat}
	return nil
}

// A proxy or tunnel closes a response that sends nothing for a while, so a
// watch that has sent nothing for 30 seconds sends a heartbeat. The test runs
// on synctest's clock, which moves only when every goroutine waits.
func TestAQuietWatchSendsAHeartbeatEvery30SecondsUntilItsClientLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		changes := newFeed()
		w, unwatch := changes.watch("")
		defer unwatch()
		ctx, leave := context.WithCancel(t.Context())
		client := &watchClient{opened: time.Now(), heard: make(chan heard, 64)}
		out := newWatchStream(ctx, changes, client, func() *jidokav1.WatchJobsResponse {
			return &jidokav1.WatchJobsResponse{Heartbeat: true}
		})
		ended := make(chan error, 1)
		go func() {
			ended <- out.follow(w, func(batch []change) error {
				return out.send(&jidokav1.WatchJobsResponse{JobId: batch[0].job})
			})
		}()

		time.Sleep(45 * time.Second)
		changes.publish(change{job: "j_1"})
		time.Sleep(2*time.Minute - 45*time.Second)
		leave()
		select {
		case err := <-ended:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("the stream ended with %v, want the client's cancel", err)
			}
		case <-time.After(time.Hour):
			t.Fatal("the stream did not end when its client left")
		}

		close(client.heard)
		var got []heard
		for message := range client.heard {
			got = append(got, message)
		}
		// The change at 45 seconds is news, so the next heartbeat waits 30
		// seconds from it.
		want := []heard{
			{at: 30 * time.Second, heartbeat: true},
			{at: 45 * time.Second, jobID: "j_1"},
			{at: 75 * time.Second, heartbeat: true},
			{at: 105 * time.Second, heartbeat: true},
		}
		if !slices.Equal(got, want) {
			t.Fatalf("in two minutes the client heard %v, want %v", got, want)
		}
	})
}

// A heartbeat keeps a stream open past a proxy's idle timeout, so a caller
// whose access ends stops getting heartbeats and the stream ends at the next
// one, even while nothing changes.
func TestAQuietWatchEndsOnceItsCallerMayNoLongerWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		changes := newFeed()
		w, unwatch := changes.watch("")
		defer unwatch()
		revoked := errors.New("session revoked")
		var access atomic.Pointer[error]
		ctx := context.WithValue(t.Context(), recheckKey{}, func() error {
			if err := access.Load(); err != nil {
				return *err
			}
			return nil
		})
		client := &watchClient{opened: time.Now(), heard: make(chan heard, 64)}
		out := newWatchStream(ctx, changes, client, func() *jidokav1.WatchJobsResponse {
			return &jidokav1.WatchJobsResponse{Heartbeat: true}
		})
		ended := make(chan error, 1)
		go func() {
			ended <- out.follow(w, func([]change) error { return nil })
		}()

		time.Sleep(40 * time.Second)
		access.Store(&revoked)
		select {
		case err := <-ended:
			if !errors.Is(err, revoked) {
				t.Fatalf("the stream ended with %v, want the failed access check", err)
			}
		case <-time.After(time.Hour):
			t.Fatal("the stream outlived its caller's access")
		}
		close(client.heard)
		var got []heard
		for message := range client.heard {
			got = append(got, message)
		}
		if want := []heard{{at: 30 * time.Second, heartbeat: true}}; !slices.Equal(got, want) {
			t.Fatalf("the client heard %v, want only the heartbeat before its access ended", got)
		}
	})
}
