package controlplane

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
)

func leads(t *testing.T, leases *database.Leases, config leaderConfig, work func(context.Context)) (stop func(), done <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		leadership{leases: leases, config: config, now: time.Now, log: io.Discard, work: work}.run(ctx, nil)
	}()
	return cancel, ended
}

func TestLeaderSupervisorMutualExclusionAndCleanHandoff(t *testing.T) {
	leases := database.NewLeases(databasetest.Open(t))

	var activeCount atomic.Int32
	var maxActive atomic.Int32
	trackActive := func(started chan struct{}) func(context.Context) {
		return func(ctx context.Context) {
			cur := activeCount.Add(1)
			for {
				prev := maxActive.Load()
				if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
					break
				}
			}
			select {
			case started <- struct{}{}:
			default:
			}
			<-ctx.Done()
			activeCount.Add(-1)
		}
	}
	config := leaderConfig{
		holderID:        "cp_rev1",
		ttl:             10 * time.Second,
		renewInterval:   100 * time.Millisecond,
		acquireInterval: 50 * time.Millisecond,
		rpcTimeout:      2 * time.Second,
		safetyMargin:    500 * time.Millisecond,
		releaseTimeout:  2 * time.Second,
		drainTimeout:    2 * time.Second,
	}

	s1Started, s2Started := make(chan struct{}, 1), make(chan struct{}, 1)
	stop1, done1 := leads(t, leases, config, trackActive(s1Started))
	select {
	case <-s1Started:
	case <-time.After(3 * time.Second):
		t.Fatal("s1 did not acquire leadership")
	}

	config.holderID = "cp_rev2"
	stop2, done2 := leads(t, leases, config, trackActive(s2Started))
	select {
	case <-s2Started:
		t.Fatal("s2 acquired leadership while s1 still held lease")
	case <-time.After(250 * time.Millisecond):
	}
	if maxActive.Load() != 1 {
		t.Fatalf("maxActive = %d, want 1", maxActive.Load())
	}

	handoffStart := time.Now()
	stop1()
	<-done1
	select {
	case <-s2Started:
	case <-time.After(2 * time.Second):
		t.Fatal("s2 did not take over within 2s after clean release")
	}
	if elapsed := time.Since(handoffStart); elapsed >= 2*time.Second {
		t.Fatalf("handoff took %s, want < 2s", elapsed)
	}
	if maxActive.Load() != 1 {
		t.Fatalf("maxActive during handoff = %d, want 1 (mutual exclusion violated)", maxActive.Load())
	}

	stop2()
	<-done2
}

func TestLeaderSupervisorTTLFailoverAndStuckWorkerSkipsRelease(t *testing.T) {
	leases := database.NewLeases(databasetest.Open(t))
	config := leaderConfig{
		holderID:        "cp_stuck",
		ttl:             600 * time.Millisecond,
		renewInterval:   200 * time.Millisecond,
		acquireInterval: 50 * time.Millisecond,
		rpcTimeout:      2 * time.Second,
		safetyMargin:    100 * time.Millisecond,
		releaseTimeout:  2 * time.Second,
		drainTimeout:    100 * time.Millisecond,
	}

	s1Started, unblockS1 := make(chan struct{}, 1), make(chan struct{})
	defer close(unblockS1)
	stop1, done1 := leads(t, leases, config, func(context.Context) {
		s1Started <- struct{}{}
		<-unblockS1
	})
	select {
	case <-s1Started:
	case <-time.After(3 * time.Second):
		t.Fatal("s1 did not acquire leadership")
	}
	stop1()
	<-done1

	config.holderID = "cp_standby"
	s2Started := make(chan struct{}, 1)
	stop2, done2 := leads(t, leases, config, func(ctx context.Context) {
		s2Started <- struct{}{}
		<-ctx.Done()
	})
	select {
	case <-s2Started:
		t.Fatal("s2 acquired immediately; stuck s1 should not have released lease")
	case <-time.After(150 * time.Millisecond):
	}
	select {
	case <-s2Started:
	case <-time.After(2 * time.Second):
		t.Fatal("s2 did not fail over after TTL expiry")
	}

	stop2()
	<-done2
}

func TestLeaderSupervisorStepsDownAtSafetyMarginOnDBError(t *testing.T) {
	db := databasetest.Open(t)
	config := leaderConfig{
		holderID:        "cp_err",
		ttl:             400 * time.Millisecond,
		renewInterval:   80 * time.Millisecond,
		acquireInterval: 50 * time.Millisecond,
		rpcTimeout:      5 * time.Second,
		safetyMargin:    150 * time.Millisecond,
		releaseTimeout:  time.Second,
		drainTimeout:    time.Second,
	}
	started, stopped := make(chan struct{}, 1), make(chan struct{}, 1)
	stop, done := leads(t, database.NewLeases(db), config, func(ctx context.Context) {
		started <- struct{}{}
		<-ctx.Done()
		stopped <- struct{}{}
	})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("leader did not start")
	}

	_ = db.Close()
	stepDownStart := time.Now()
	select {
	case <-stopped:
		if elapsed := time.Since(stepDownStart); elapsed > 600*time.Millisecond {
			t.Fatalf("proactive step-down took %s, expected promptly at safety margin", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("leader did not proactively step down after DB became unavailable")
	}
	stop()
	<-done
}
