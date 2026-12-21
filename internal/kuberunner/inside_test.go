package kuberunner

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// A step has the same user as the runner in the Pod. So the request, which
// holds the result key, must be gone before the first step starts.
func TestNoStepFindsTheResultKey(t *testing.T) {
	t.Setenv(runner.AccessEnv, "")
	t.Setenv(runner.WarmEnv, "")
	shared, err := egress.NewShared(nil, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(shared.Close)
	password := egress.NewPassword()
	authority, err := shared.Register(egress.Registration{Password: password, Seconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	exchange, source, home := t.TempDir(), t.TempDir(), t.TempDir()
	request := podRequest{
		RunRequest: runnerv1.RunRequest{RunID: fixtureRun, TimeoutMillis: time.Minute.Milliseconds(), Steps: []runnerv1.Step{
			{Name: "look", Run: `test ! -e "` + filepath.Join(exchange, "request.json") + `"`},
		}},
		Access:    egress.Access{Proxy: "http://run:" + password + "@egress:3128", Authority: string(authority), Direct: "localhost"},
		ResultKey: runner.NewResultKey(),
	}
	if err := os.WriteFile(filepath.Join(exchange, "request.json"), mustJSON(request), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	finished := make(chan error, 1)
	go func() { finished <- Inside(ctx, exchange, source, home) }()
	waitContext, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := waitFile(waitContext, filepath.Join(exchange, "done")); err != nil {
		t.Fatal(err)
	}
	stop()
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(exchange, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := runner.OpenResult(body, request.ResultKey)
	if err != nil || result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
}
