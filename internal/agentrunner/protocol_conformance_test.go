package agentrunner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/api/runner/conformance"
)

// Every runner kind speaks the runner protocol as the spec says. The daemon
// runs as jidoka runner start runs it, with its real executor; only docker,
// kubectl and the E2B API are fake. The kinds run side by side. The local
// and Docker runners keep warm workspaces, and every kind passes
// ANTHROPIC_API_KEY to its steps.
func TestProtocolConformance(t *testing.T) {
	const heartbeat = 300 * time.Millisecond
	for _, kind := range runnerTypes {
		t.Run(kind.name, func(t *testing.T) {
			t.Parallel()
			conformance.Run(t, conformance.Options{HeartbeatInterval: heartbeat, SecretVariable: "ANTHROPIC_API_KEY"}, func(t *testing.T, target conformance.Target) {
				executor, runnerConfig := kind.build(t, t.TempDir())
				runnerConfig.ControlPlane = target.ControlPlane
				runnerConfig.TokenFile = filepath.Join(t.TempDir(), "token")
				if err := os.WriteFile(runnerConfig.TokenFile, []byte(target.Token+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				log := &lockedLog{}
				daemon, err := NewDaemon(runnerConfig, executor, log)
				if err != nil {
					t.Fatal(err)
				}
				daemon.heartbeatInterval = heartbeat
				daemon.eventInterval = 100 * time.Millisecond
				ctx, stop := context.WithCancel(context.Background())
				done := make(chan error, 1)
				go func() { done <- daemon.Run(ctx) }()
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
		})
	}
}

// lockedLog is a log that slots can write to at once.
type lockedLog struct {
	mu      sync.Mutex
	builder strings.Builder
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.builder.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.builder.String()
}
