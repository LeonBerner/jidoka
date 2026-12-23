package controlplane_test

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
)

func newWithApp(t *testing.T, app *config.GitHubApp, runTimeout string, loaded *factory.Factory) error {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	put(t, path, fmt.Sprintf("server:\n  run_timeout: %s\ngithub:\n  handle: %s\n  app:\n    id: %d\n    private_key_file: %s\n", runTimeout, planetest.Handle, app.ID, app.PrivateKeyFile))
	settings, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = controlplane.New(settings, planetest.OpenStores(t), loaded, planetest.Version, io.Discard)
	return err
}

func TestNewLoadsTheGitHubApp(t *testing.T) {
	p, _ := startWithApp(t, []string{planetest.Repository}, []string{planetest.Repository})
	p.StartJob(t, planetest.NewJob("needs-a-token"))
	if run := p.NewRunner(t, "vm").Next(t); run.ForgeToken != planetest.AppToken {
		t.Fatalf("the run got the token %q, want one from the app", run.ForgeToken)
	}
}

func TestNewRejectsAGitHubAppItCannotUse(t *testing.T) {
	app := planetest.NewGitHubAPI(t).App(t)
	if err := os.WriteFile(app.PrivateKeyFile, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := newWithApp(t, app, "1h", planetest.Steps(runnerv1.Step{Name: "work", Run: "true"})); err == nil || !strings.Contains(err.Error(), "private key") {
		t.Fatalf("error = %v", err)
	}
}

func TestNewRejectsAStepThatCouldOutliveAnAppToken(t *testing.T) {
	pipeline := func(timeout time.Duration, steps ...time.Duration) *factory.Factory {
		loaded := factory.Pipeline{Name: "default", Timeout: timeout}
		for index, step := range steps {
			loaded.Steps = append(loaded.Steps, runnerv1.Step{Name: fmt.Sprintf("step%d", index+1), Run: "true", TimeoutMillis: step.Milliseconds()})
		}
		return planetest.Pipelines(loaded)
	}
	app := planetest.NewGitHubAPI(t).App(t)
	for _, test := range []struct {
		name       string
		runTimeout string
		loaded     *factory.Factory
		want       string
	}{
		{"a step with no timeout gets the whole run_timeout", "2h", planetest.Steps(runnerv1.Step{Name: "work", Run: "true"}), `pipeline "default" step "work" may run 2h0m0s (run_timeout)`},
		{"a step with no timeout gets the whole pipeline timeout", "1h", pipeline(90*time.Minute, 0), `pipeline "default" step "step1" may run 1h30m0s (the pipeline's timeout)`},
		{"a step timeout longer than a token", "1h", pipeline(3*time.Hour, 30*time.Minute, 2*time.Hour), `pipeline "default" step "step2" may run 2h0m0s (its own timeout)`},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := newWithApp(t, app, test.runTimeout, test.loaded)
			if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), "GitHub App tokens last 1h0m0s") {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestNewAllowsALongRunWhoseEveryStepFitsInAToken(t *testing.T) {
	app := planetest.NewGitHubAPI(t).App(t)
	long := planetest.Pipelines(factory.Pipeline{Name: "default", Timeout: 3 * time.Hour, Steps: []runnerv1.Step{
		{Name: "work", Run: "true", TimeoutMillis: time.Hour.Milliseconds()},
		{Name: "review", Run: "true", TimeoutMillis: 45 * time.Minute.Milliseconds()},
	}})
	if err := newWithApp(t, app, "4h", long); err != nil {
		t.Fatal(err)
	}
	short := planetest.Pipelines(factory.Pipeline{Name: "default", Timeout: 50 * time.Minute, Steps: []runnerv1.Step{{Name: "work", Run: "true", TimeoutMillis: (2 * time.Hour).Milliseconds()}}})
	if err := newWithApp(t, app, "1h", short); err != nil {
		t.Fatal(err)
	}
}
