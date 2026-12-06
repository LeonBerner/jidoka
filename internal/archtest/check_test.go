package archtest

import (
	"strings"
	"testing"
)

func TestCheckReportsANewViolation(t *testing.T) {
	graph := map[string][]string{
		"internal/engine": {"internal/runner", "internal/jobs/store"},
	}
	rules := []rule{{from: []string{"internal/engine"}, mustNot: []string{"internal/runner"}, why: "wire types live in the contract"}}

	problems := check(graph, rules, nil)

	if len(problems) != 1 || !strings.Contains(problems[0], "internal/engine imports internal/runner") || !strings.Contains(problems[0], "wire types live in the contract") {
		t.Fatalf("problems = %q, want one naming the import and the rule's reason", problems)
	}
}

func TestCheckAcceptsAnAllowlistedViolation(t *testing.T) {
	graph := map[string][]string{"internal/engine": {"internal/runner"}}
	rules := []rule{{from: []string{"internal/engine"}, mustNot: []string{"internal/runner"}}}
	allowed := map[string]string{"internal/engine -> internal/runner": "A3"}

	if problems := check(graph, rules, allowed); len(problems) != 0 {
		t.Fatalf("problems = %q, want none", problems)
	}
}

func TestCheckAsksToDeleteAnAllowlistEntryOnceItIsFixed(t *testing.T) {
	graph := map[string][]string{"internal/engine": {"internal/jobs/store"}}
	rules := []rule{{from: []string{"internal/engine"}, mustNot: []string{"internal/runner"}}}
	allowed := map[string]string{"internal/engine -> internal/runner": "A3"}

	problems := check(graph, rules, allowed)

	if len(problems) != 1 || !strings.Contains(problems[0], "delete") || !strings.Contains(problems[0], "internal/engine -> internal/runner") {
		t.Fatalf("problems = %q, want one asking to delete the fixed entry", problems)
	}
}

func TestAnAllowListRuleRejectsAnythingItDoesNotName(t *testing.T) {
	graph := map[string][]string{
		"internal/forge/github": {"internal/forge", "internal/jobs"},
		"internal/protocol":     {"internal/forge"},
	}
	rules := []rule{
		{from: []string{"internal/forge/github"}, mayOnly: []string{"internal/forge"}, why: "adapters import ports only"},
		{from: []string{"internal/protocol"}, why: "the contract imports nothing"},
	}

	problems := check(graph, rules, nil)

	want := []string{"internal/forge/github imports internal/jobs", "internal/protocol imports internal/forge"}
	if len(problems) != len(want) {
		t.Fatalf("problems = %q, want %d", problems, len(want))
	}
	for i, w := range want {
		if !strings.Contains(problems[i], w) {
			t.Errorf("problems[%d] = %q, want it to name %q", i, problems[i], w)
		}
	}
}

func TestCheckReportsAnImportOnceWhenSeveralRulesForbidIt(t *testing.T) {
	graph := map[string][]string{"internal/engine": {"internal/runner"}}
	rules := []rule{
		{from: []string{"internal/engine"}, mustNot: []string{"internal/runner"}},
		{from: []string{"internal/..."}, mustNot: []string{"internal/runner"}},
	}

	if problems := check(graph, rules, nil); len(problems) != 1 {
		t.Fatalf("problems = %q, want one", problems)
	}
}

func TestPatternsMatchAPackageOrEverythingBelowIt(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"internal/forge", "internal/forge", true},
		{"internal/forge", "internal/forge/github", false},
		{"internal/forge/github/...", "internal/forge/github", true},
		{"internal/forge/github/...", "internal/forge/github/internal/ghclient", true},
		{"internal/forge/github/...", "internal/forge/githubx", false},
		{"internal/...", "internal/cli", true},
		{"internal/...", "cmd/jidoka", false},
	}
	for _, c := range cases {
		if got := matches(c.pattern, c.path); got != c.want {
			t.Errorf("matches(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

func TestARuleCanExemptPackagesItsPatternCovers(t *testing.T) {
	graph := map[string][]string{
		"cmd/jidoka":       {"internal/cli"},
		"internal/cli":     {"internal/cli/sub"},
		"internal/cli/sub": nil,
		"internal/engine":  {"internal/cli"},
	}
	rules := []rule{{from: []string{"internal/..."}, except: []string{"internal/cli/..."}, mustNot: []string{"internal/cli/..."}}}

	problems := check(graph, rules, nil)

	if len(problems) != 1 || !strings.Contains(problems[0], "internal/engine imports internal/cli") {
		t.Fatalf("problems = %q, want only the engine's import", problems)
	}
}
