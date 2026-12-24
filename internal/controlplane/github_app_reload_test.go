package controlplane_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
)

func TestReloadRunsTheKeyCommandAgainAndKeepsTheOldKeyWhenItFails(t *testing.T) {
	github := planetest.NewGitHubAPI(t)
	github.App(t, "owner/alpha")
	r := startReloadable(t, planetest.Options{GitHubAPI: github})
	key := filepath.Join(string(r.files), "app.pem")
	useKey := func() {
		t.Helper()
		made, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		put(t, key, string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(made)})))
	}
	reloads := func(want ...string) {
		t.Helper()
		if reloaded := r.reload(t); !slices.Equal(reloaded.Changed, want) {
			t.Fatalf("changed = %q, want %q", reloaded.Changed, want)
		}
	}
	works := func(job string) {
		t.Helper()
		if app := githubSettings(t, r.Plane, true).App; app.GetId() != 7 || app.GetName() != planetest.AppSlug+"[bot]" || app.GetError() != "" {
			t.Fatalf("app = %v, want one that GitHub answers", app)
		}
		r.start(t, job, "default")
		runner := r.NewRunner(t, job)
		run := runner.Next(t)
		if run.ForgeToken != planetest.AppToken {
			t.Fatalf("the run got the token %q, want one from the app", run.ForgeToken)
		}
		runner.Complete(t, run.RunID, planetest.Succeeded("Done."))
	}

	useKey()
	r.files.configure(t, strings.Replace(withSections(), "github:\n", "github:\n  app:\n    id: 7\n    private_key_command: [sh, -c, \"echo run >> runs && cat app.pem\"]\n", 1))
	reloads("github.app: enabled")
	reloads()
	useKey()
	reloads("github.app: updated")
	works("with-the-new-key")

	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	r.refuses(t, "private key from the command sh")
	works("after-the-command-failed")
	if runs, err := os.ReadFile(filepath.Join(string(r.files), "runs")); err != nil || strings.Count(string(runs), "run") != 4 {
		t.Fatalf("four reloads ran the command: %q, err = %v", runs, err)
	}
}
