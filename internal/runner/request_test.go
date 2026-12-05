package runner

import (
	"errors"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestRunTokenPrefersTheRunsOwnToken(t *testing.T) {
	for _, test := range []struct{ own, fallback, want string }{
		{"ghs_run", "ghp_runner", "ghs_run"},
		{"", "ghp_runner", "ghp_runner"},
	} {
		if got, err := RunToken(runnerv1.RunRequest{ForgeToken: test.own}, test.fallback); err != nil || got != test.want {
			t.Fatalf("%+v: got %q, err = %v", test, got, err)
		}
	}
	if _, err := RunToken(runnerv1.RunRequest{}, ""); !errors.Is(err, ErrNoForgeToken) {
		t.Fatalf("error = %v", err)
	}
}
