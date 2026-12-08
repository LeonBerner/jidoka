package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/api/runner/conformance"
	"github.com/LeonBerner/jidoka/api/runner/sdk"
)

func TestTheExampleRunnerPassesTheConformanceSuite(t *testing.T) {
	const heartbeat = 300 * time.Millisecond
	conformance.Run(t, conformance.Options{HeartbeatInterval: heartbeat}, func(t *testing.T, target conformance.Target) {
		runner := config(target.ControlPlane, target.Token, t.TempDir(), 2)
		runner.HeartbeatInterval = heartbeat
		runner.EventInterval = 100 * time.Millisecond
		log := &lockedBuilder{}
		runner.Log = log
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- sdk.Run(ctx, runner, shell{data: runner.DataDirectory}) }()
		t.Cleanup(func() {
			stop()
			if err := <-done; err != nil {
				t.Error(err)
			}
			if t.Failed() {
				t.Logf("the runner's log:\n%s", log)
			}
		})
	})
}

// lockedBuilder is a log that slots can write to at once.
type lockedBuilder struct {
	mu      sync.Mutex
	builder strings.Builder
}

func (b *lockedBuilder) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.builder.Write(p)
}

func (b *lockedBuilder) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.builder.String()
}
