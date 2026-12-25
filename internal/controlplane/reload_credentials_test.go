package controlplane_test

import (
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/forge"
)

func TestReloadNamesChangedTrackerCredentialsAndNeverPrintsThem(t *testing.T) {
	t.Setenv(config.LinearClientIDEnv, "")
	t.Setenv(config.LinearClientSecretEnv, "")
	t.Setenv(config.LinearTokenEnv, "first-linear-token")
	t.Setenv(forge.GitHubTokenEnv, "first-github-token")
	linear := newLinear(t)
	r := startReloadable(t, planetest.Options{LinearURL: linear.URL}, "linear:\n  app_user_id: app-1\n  allowed_users: [user-1]\n  teams:\n    ENG: owner/alpha\n", "github_issues:\n  label: bot-work\n")
	linear.asked(t, "Bearer first-linear-token")
	pollsAgain(t, r.Plane, "owner/alpha", 0)
	reloads := func(want ...string) {
		t.Helper()
		if reloaded := r.reload(t); !slices.Equal(reloaded.Changed, want) {
			t.Fatalf("changed = %q, want %q", reloaded.Changed, want)
		}
	}
	requests := func() int {
		linear.mu.Lock()
		defer linear.mu.Unlock()
		return len(linear.tokens)
	}
	keepsLinear := func(reload func()) {
		t.Helper()
		before := requests()
		reload()
		time.Sleep(100 * time.Millisecond)
		if after := requests(); after != before {
			t.Fatalf("Linear was asked %d more times, want the poller that ran", after-before)
		}
	}

	r.keepsItsPoller(t, func() { keepsLinear(func() { reloads() }) })
	r.keepsItsPoller(t, func() {
		t.Setenv(config.LinearTokenEnv, "second-linear-token")
		reloads("linear: updated (credentials)")
		linear.asked(t, "Bearer second-linear-token")

		t.Setenv(config.LinearClientIDEnv, "linear-client-id")
		t.Setenv(config.LinearClientSecretEnv, "first-linear-secret")
		reloads("linear: updated (credentials)")
		linear.signedIn(t, "linear-client-id first-linear-secret")

		t.Setenv(config.LinearClientSecretEnv, "second-linear-secret")
		reloads("linear: updated (credentials)")
		linear.signedIn(t, "linear-client-id second-linear-secret")
		linear.asked(t, "Bearer from-the-credentials")
	})
	polled := pollsOf(r.Plane, "owner/alpha")
	keepsLinear(func() {
		t.Setenv(forge.GitHubTokenEnv, "second-github-token")
		reloads("github_issues: updated (token)")
		pollsAgain(t, r.Plane, "owner/alpha", polled)
	})
}
