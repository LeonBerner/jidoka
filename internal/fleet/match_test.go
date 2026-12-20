package fleet

import (
	"slices"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestLackingNamesWhatTheClosestRunnerLacks(t *testing.T) {
	probed := func(harnesses ...string) Runner { return Runner{Harnesses: harnesses, Probed: true} }
	want := Needs{Harnesses: []string{"agy", "claude", "codex"}}
	for _, test := range []struct {
		name   string
		online []Runner
		want   []string
	}{
		{"no runner online", nil, nil},
		{"a runner has them all", []Runner{probed("claude"), probed("agy", "claude", "codex")}, nil},
		{"a runner that did not look may have them", []Runner{probed(), {}}, nil},
		{"the closest runner", []Runner{probed("claude"), probed("agy", "claude"), probed("codex")}, []string{"codex"}},
		{"the first of equals", []Runner{probed("claude"), probed("codex")}, []string{"agy", "codex"}},
	} {
		if got := Lacking(test.online, want).Harnesses; !slices.Equal(got, test.want) {
			t.Errorf("%s: missing = %v, want %v", test.name, got, test.want)
		}
	}
	if got := Lacking([]Runner{probed()}, Needs{}); got.Count() != 0 {
		t.Errorf("a job that needs nothing: missing = %+v", got)
	}

	// An acp agent's program is a harness like any other. A probed runner that
	// does not offer it lacks it, and one that did not look may have it.
	acp := Needs{Harnesses: []string{"acp:opencode", "claude"}}
	if got := Lacking([]Runner{probed("claude", "acp:gemini")}, acp); !slices.Equal(got.Harnesses, []string{"acp:opencode"}) || got.String() != "harness acp:opencode" {
		t.Errorf("a runner without the program: missing = %+v, reads %q", got, got.String())
	}
	if got := Lacking([]Runner{probed("acp:opencode", "claude")}, acp); got.Count() != 0 {
		t.Errorf("a runner with the program: missing = %+v", got)
	}
	if got := Lacking([]Runner{{}}, acp); got.Count() != 0 {
		t.Errorf("a runner that did not look: missing = %+v", got)
	}

	gvisor := Needs{Isolation: runnerv1.IsolationGVisor}
	container := Runner{Isolation: runnerv1.IsolationContainer}
	if got := Lacking([]Runner{container, {}}, gvisor); got.Isolation != runnerv1.IsolationGVisor || got.Count() != 1 {
		t.Errorf("no runner gives gVisor: missing = %+v, want isolation gvisor", got)
	}
	if got := Lacking([]Runner{container, {Isolation: runnerv1.IsolationMicroVM}}, gvisor); got.Count() != 0 {
		t.Errorf("a microVM runner gives more than gVisor: missing = %+v", got)
	}
}

func TestNeedsReadAsASentence(t *testing.T) {
	for _, test := range []struct {
		needs Needs
		want  string
	}{
		{Needs{}, ""},
		{Needs{Labels: []string{"gpu"}}, "label gpu"},
		{Needs{Harnesses: []string{"claude", "codex"}, Labels: []string{"arm64", "gpu", "macos"}}, "harnesses claude and codex and labels arm64, gpu and macos"},
		{Needs{Harnesses: []string{"codex"}, Labels: []string{"gpu"}, Isolation: runnerv1.IsolationGVisor}, "harness codex, label gpu and at least gvisor isolation"},
	} {
		if got := test.needs.String(); got != test.want {
			t.Errorf("%+v reads %q, want %q", test.needs, got, test.want)
		}
	}
}

func TestOnlineKeepsTheRunnersThatMadeContactRecently(t *testing.T) {
	now := time.Now()
	runners := []Runner{
		{Name: "now", LastContact: now},
		{Name: "a minute ago", LastContact: now.Add(-time.Minute)},
		{Name: "an hour ago", LastContact: now.Add(-time.Hour)},
		{Name: "never"},
	}
	var names []string
	for _, runner := range Online(runners, now) {
		names = append(names, runner.Name)
	}
	if want := []string{"now", "a minute ago"}; !slices.Equal(names, want) {
		t.Errorf("online = %v, want %v", names, want)
	}
}
