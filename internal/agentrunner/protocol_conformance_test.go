package agentrunner

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/api/runner/conformance"
	"github.com/LeonBerner/jidoka/internal/config"
)

// realDockerImageEnv names a runner image built from this tree, such as
// docker build --target runner -f deploy/docker/Dockerfile makes. With it set,
// TestProtocolConformanceOnRealDocker runs the suite on the real docker.
const realDockerImageEnv = "JIDOKA_TEST_DOCKER_IMAGE"

// Every runner kind speaks the runner protocol as the spec says. The daemon
// runs as jidoka runner start runs it, with its real executor; only docker,
// kubectl and the E2B API are fake. The kinds run side by side. The local
// and Docker runners keep warm workspaces, and every kind passes
// ANTHROPIC_API_KEY to its steps.
func TestProtocolConformance(t *testing.T) {
	for _, kind := range runnerTypes {
		t.Run(kind.name, func(t *testing.T) {
			t.Parallel()
			protocolConformance(t, kind.build)
		})
	}
}

// The Docker runner speaks the runner protocol on the real docker too, in
// the image realDockerImageEnv names, and keeps warm workspaces there.
func TestProtocolConformanceOnRealDocker(t *testing.T) {
	image := useRealDocker(t)
	protocolConformance(t, func(t *testing.T, data string) (Executor, config.Runner) {
		runnerConfig := config.Runner{DataDirectory: data, Slots: 1, WarmWorkspaces: true, Docker: &config.Docker{Image: image, Env: []string{"ANTHROPIC_API_KEY"}}}
		executor, err := NewDocker(t.Context(), runnerConfig, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(executor.Close)
		return executor, runnerConfig
	})
}

// useRealDocker takes the fake docker off PATH and returns the image to run,
// or skips the test when realDockerImageEnv names none.
func useRealDocker(t *testing.T) string {
	t.Helper()
	image := os.Getenv(realDockerImageEnv)
	if image == "" {
		t.Skipf("set %s to a runner image built from this tree to run this on the real docker", realDockerImageEnv)
	}
	t.Setenv("PATH", strings.Join(slices.DeleteFunc(filepath.SplitList(os.Getenv("PATH")), func(directory string) bool { return directory == fakeBin }), string(os.PathListSeparator)))
	return image
}

// protocolConformance runs the runner conformance suite on a daemon whose
// executor build makes.
func protocolConformance(t *testing.T, build func(t *testing.T, data string) (Executor, config.Runner)) {
	const heartbeat = 300 * time.Millisecond
	conformance.Run(t, conformance.Options{HeartbeatInterval: heartbeat, SecretVariable: "ANTHROPIC_API_KEY"}, func(t *testing.T, target conformance.Target) {
		executor, runnerConfig := build(t, t.TempDir())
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
