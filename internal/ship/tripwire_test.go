package ship

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/forge"
)

func TestCheckTripwireCleanChangePasses(t *testing.T) {
	git := func(_ context.Context, stdout io.Writer, args ...string) (string, error) {
		switch {
		case len(args) >= 4 && args[0] == "diff" && args[1] == "--no-renames" && args[2] == "--name-only" && args[3] == "-z":
			_, _ = io.WriteString(stdout, "pkg/math/multiply.go\x00pkg/math/multiply_test.go\x00")
		case len(args) >= 3 && args[0] == "diff" && args[1] == "--no-renames" && args[2] == "--unified=0":
			_, _ = io.WriteString(stdout, "+++ b/pkg/math/multiply_test.go\n+func TestMultiply(t *testing.T) { os.Exit(1) }\n")
		default:
			t.Fatalf("unexpected git call: %v", args)
		}
		return "", nil
	}
	findings, err := CheckTripwire(t.Context(), git, "origin/main")
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 0 {
		t.Fatalf("expected no tripwire findings, got %v", findings)
	}
}

func TestCheckTripwireCatchesProtectedPathsAndSkippedTests(t *testing.T) {
	git := func(_ context.Context, stdout io.Writer, args ...string) (string, error) {
		switch {
		case len(args) >= 4 && args[0] == "diff" && args[1] == "--no-renames" && args[2] == "--name-only" && args[3] == "-z":
			_, _ = io.WriteString(stdout, strings.Join([]string{
				".github/workflows/déploy.yml",
				"ci.yml.disabled",
				".jidoka/merge-policy.md",
				"db/migrations/004_drop_users.sql",
				"pkg/calc/calc_test.go",
				"web/app.test.js",
				"src/__tests__/widget.js",
				"src/lib.rs",
			}, "\x00")+"\x00")
		case len(args) >= 3 && args[0] == "diff" && args[1] == "--no-renames" && args[2] == "--unified=0":
			_, _ = io.WriteString(stdout, strings.Join([]string{
				"--- a/pkg/calc/calc_test.go",
				"+++ b/pkg/calc/calc_test.go",
				"@@ -10,0 +11 @@",
				"-\t// removed",
				"+\tt.Skip(\"flaky\")",
				"--- a/web/app.test.js",
				"+++ b/web/app.test.js",
				"@@ -5,0 +6 @@",
				"+test.skip('broken', () => {});",
				"+  xit('also skipped', () => {});",
				"--- a/src/__tests__/widget.js",
				"+++ b/src/__tests__/widget.js",
				"@@ -1,0 +2 @@",
				"+describe.skip('widget', () => {});",
				"--- a/src/lib.rs",
				"+++ b/src/lib.rs",
				"@@ -20,0 +21 @@",
				"+#[ignore = \"flaky\"]",
			}, "\n")+"\n")
		default:
			t.Fatalf("unexpected git call: %v", args)
		}
		return "", nil
	}
	findings, err := CheckTripwire(t.Context(), git, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"modifies workflow file .github/workflows/déploy.yml",
		"modifies merge policy .jidoka/merge-policy.md",
		"modifies migration db/migrations/004_drop_users.sql",
		"skips tests in pkg/calc/calc_test.go (t.Skip)",
		"skips tests in web/app.test.js (test.skip)",
		"skips tests in web/app.test.js (xit)",
		"skips tests in src/__tests__/widget.js (describe.skip)",
		"skips tests in src/lib.rs (#[ignore])",
	}
	if strings.Join(findings, "\n") != strings.Join(want, "\n") {
		t.Fatalf("findings =\n%s\nwant:\n%s", strings.Join(findings, "\n"), strings.Join(want, "\n"))
	}
}

func TestApplyTripwireOverridesApprovedGateAndPersists(t *testing.T) {
	dir := t.TempDir()
	original := Gate{Decision: GateApprove, Risk: RiskLow, Reason: "Looks tiny."}
	updated, err := ApplyTripwire(dir, original, []string{"modifies workflow file .github/workflows/ship.yml"})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Decision != GateHumanReview || updated.Risk != RiskHigh || !updated.Tripwire {
		t.Fatalf("unexpected overridden gate: %+v", updated)
	}
	reloaded, err := ReadGate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded != updated {
		t.Fatalf("persisted gate = %+v, want %+v", reloaded, updated)
	}
}

func TestGateLabelAndAutoCreateFallback(t *testing.T) {
	cases := []struct {
		name      string
		gate      Gate
		willMerge bool
		autoMerge bool
		wantLabel string
	}{
		{"tripwire", Gate{Decision: GateHumanReview, Risk: RiskHigh, Tripwire: true}, false, true, "merge-gate:tripwire"},
		{"auto-merge", Gate{Decision: GateApprove, Risk: RiskLow}, true, true, "merge-gate:auto-merge"},
		{"observe", Gate{Decision: GateApprove, Risk: RiskLow}, false, false, "merge-gate:observe"},
		{"human-review", Gate{Decision: GateHumanReview, Risk: RiskMedium}, false, true, "merge-gate:human-review"},
	}
	for _, tc := range cases {
		label, color, desc := GateLabel(tc.gate, tc.willMerge, tc.autoMerge)
		if label != tc.wantLabel || color == "" || desc == "" {
			t.Errorf("%s: GateLabel = (%q, %q, %q), want %q", tc.name, label, color, desc, tc.wantLabel)
		}
	}

	// Merge creates the label, with its color, before it labels the pull request.
	dir := control(t, accepted)
	writeGate(t, dir, `{"decision":"human_review","risk":"high","reason":"Tripwire: modifies workflow file .github/workflows/ci.yml","tripwire":true}`)
	gh := stepForge(forge.PROpen, "")
	if err := Merge(t.Context(), MergeOptions{Control: dir, Branch: "jidoka/t_1", AutoMerge: true, RequireGate: true, Forge: gh, Repo: testRepo}); err != nil {
		t.Fatal(err)
	}
	want := []string{"find jidoka/t_1", "comment 7", "ensure-label merge-gate:tripwire b60205", "add-label 7 merge-gate:tripwire"}
	if !slices.Equal(gh.Calls, want) {
		t.Fatalf("calls = %q, want %q", gh.Calls, want)
	}
	if !strings.Contains(gh.PR.Comments[0].Body, "Human review required (tripwire)") {
		t.Fatalf("expected tripwire heading in comment: %q", gh.PR.Comments[0].Body)
	}
}

func TestMergeRemovesStaleOutcomeLabelsOnRerun(t *testing.T) {
	dir := control(t, accepted)
	writeGate(t, dir, `{"decision":"human_review","risk":"high","reason":"Tripwire: modifies workflow file .github/workflows/ci.yml","tripwire":true}`)
	gh := stepForge(forge.PROpen, "sha2")
	gh.PR.Labels = []string{"merge-gate:auto-merge", "bug"}
	if err := Merge(t.Context(), MergeOptions{Control: dir, Branch: "jidoka/t_1", AutoMerge: true, RequireGate: true, Forge: gh, Repo: testRepo}); err != nil {
		t.Fatal(err)
	}
	// The unrelated bug label stays.
	want := []string{"find jidoka/t_1", "comment 7", "ensure-label merge-gate:tripwire b60205", "add-label 7 merge-gate:tripwire", "remove-label 7 merge-gate:auto-merge"}
	if !slices.Equal(gh.Calls, want) {
		t.Fatalf("calls = %q, want %q", gh.Calls, want)
	}
}
