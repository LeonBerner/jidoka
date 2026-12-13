package ship

import (
	"context"
	"io"
	"os"
	"path/filepath"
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
		case len(args) >= 3 && args[0] == "diff" && args[1] == "--find-renames" && args[2] == "--unified=0":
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
				".forgejo/workflows/test.yaml",
				".Gitea/workflows/release.yml",
				"ci.yml.disabled",
				".claude/settings.json",
				".mcp.json",
				".codex/config.toml",
				"docs/.claude-notes.md",
				".jidoka/merge-policy.md",
				".jidoka/verify/outbox-delivery/SKILL.md",
				".jidoka/verify/outbox-delivery/outbox.cfg",
				".jidoka/verify.md",
				"db/migrations/004_drop_users.sql",
				"pkg/calc/calc_test.go",
				"web/app.test.js",
				"src/__tests__/widget.js",
				"src/lib.rs",
			}, "\x00")+"\x00")
		case len(args) >= 3 && args[0] == "diff" && args[1] == "--find-renames" && args[2] == "--unified=0":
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
		"modifies workflow file .forgejo/workflows/test.yaml",
		"modifies workflow file .Gitea/workflows/release.yml",
		"modifies agent settings .claude/settings.json",
		"modifies agent settings .mcp.json",
		"modifies agent settings .codex/config.toml",
		"modifies merge policy .jidoka/merge-policy.md",
		"modifies formal check .jidoka/verify/outbox-delivery/SKILL.md",
		"modifies formal check .jidoka/verify/outbox-delivery/outbox.cfg",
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
	if err := Merge(t.Context(), MergeOptions{Control: dir, Handoff: handoffIn(t, dir), Branch: "jidoka/j_1", AutoMerge: true, RequireGate: true, Forge: gh, Repo: testRepo}); err != nil {
		t.Fatal(err)
	}
	want := []string{"find jidoka/j_1", "comment 7", "ensure-label merge-gate:tripwire b60205", "add-label 7 merge-gate:tripwire"}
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
	if err := Merge(t.Context(), MergeOptions{Control: dir, Handoff: handoffIn(t, dir), Branch: "jidoka/j_1", AutoMerge: true, RequireGate: true, Forge: gh, Repo: testRepo}); err != nil {
		t.Fatal(err)
	}
	// The unrelated bug label stays.
	want := []string{"find jidoka/j_1", "comment 7", "ensure-label merge-gate:tripwire b60205", "add-label 7 merge-gate:tripwire", "remove-label 7 merge-gate:auto-merge"}
	if !slices.Equal(gh.Calls, want) {
		t.Fatalf("calls = %q, want %q", gh.Calls, want)
	}
}

// skippedTestFile is Go test code with a test that is already skipped.
const skippedTestFile = "package old\n\nimport \"testing\"\n\nfunc TestNeedsGit(t *testing.T) {\n\tt.Skip(\"git not available\")\n}\n\nfunc TestOne(t *testing.T) {}\n\nfunc TestTwo(t *testing.T) {}\n\nfunc TestThree(t *testing.T) {}\n"

// tripwireRepo makes a repository whose main branch has skippedTestFile at
// path, lets branch shape the job branch and runs the tripwire on it against
// main.
func tripwireRepo(t *testing.T, path string, branch func(repo string)) []string {
	t.Helper()
	repo := t.TempDir()
	run(t, repo, "init", "--quiet")
	if err := os.MkdirAll(filepath.Join(repo, filepath.Dir(path)), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(repo, path), skippedTestFile)
	run(t, repo, "add", ".")
	run(t, repo, "commit", "--quiet", "-m", "Start")
	run(t, repo, "checkout", "--quiet", "-b", "jidoka/j_1")
	branch(repo)
	run(t, repo, "add", "--all")
	run(t, repo, "commit", "--quiet", "-m", "Change")
	findings, err := CheckTripwire(t.Context(), repoGit(repo), "main")
	if err != nil {
		t.Fatal(err)
	}
	return findings
}

// Moving a test file keeps the skips it already had, so it trips nothing.
func TestCheckTripwireIgnoresSkipsAMovedTestFileAlreadyHad(t *testing.T) {
	findings := tripwireRepo(t, "old/old_test.go", func(repo string) {
		run(t, repo, "mv", "old", "new")
		run(t, repo, "mv", "new/old_test.go", "new/new_test.go")
	})
	if len(findings) != 0 {
		t.Fatalf("findings = %v", findings)
	}
}

// A skip added while moving a test file still trips.
func TestCheckTripwireCatchesASkipAddedToAMovedTestFile(t *testing.T) {
	findings := tripwireRepo(t, "old/old_test.go", func(repo string) {
		run(t, repo, "mv", "old/old_test.go", "old/new_test.go")
		path := filepath.Join(repo, "old", "new_test.go")
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		write(t, path, strings.Replace(string(body), "func TestOne(t *testing.T) {}", "func TestOne(t *testing.T) {\n\tt.Skip(\"later\")\n}", 1))
	})
	want := "skips tests in old/new_test.go (t.Skip)"
	if !slices.Contains(findings, want) {
		t.Fatalf("findings = %v, want %q", findings, want)
	}
}

// A file that only becomes a test file when moved is new test code, so its
// skips trip.
func TestCheckTripwireCatchesSkipsInAFileMovedIntoATestName(t *testing.T) {
	findings := tripwireRepo(t, "old/helpers.go", func(repo string) {
		run(t, repo, "mv", "old/helpers.go", "old/helpers_test.go")
	})
	want := "skips tests in old/helpers_test.go (t.Skip)"
	if !slices.Contains(findings, want) {
		t.Fatalf("findings = %v, want %q", findings, want)
	}
}

// TripwireFindings reads every path a forge's unified diff names: edits,
// additions, deletions, renames in either direction, binary and mode-only
// changes, and paths git quotes.
func TestTripwireFindingsReadsEveryPathAForgesDiffNames(t *testing.T) {
	cases := map[string]struct {
		diff string
		want []string
	}{
		"edit": {
			"diff --git a/.github/workflows/ci.yml b/.github/workflows/ci.yml\n--- a/.github/workflows/ci.yml\n+++ b/.github/workflows/ci.yml\n@@ -1 +1 @@\n-a\n+b\n",
			[]string{"modifies workflow file .github/workflows/ci.yml"},
		},
		"deletion": {
			"diff --git a/db/migrations/001.sql b/db/migrations/001.sql\ndeleted file mode 100644\n--- a/db/migrations/001.sql\n+++ /dev/null\n@@ -1 +0,0 @@\n-create table t();\n",
			[]string{"modifies migration db/migrations/001.sql"},
		},
		"rename out of a protected folder": {
			"diff --git a/.github/workflows/ci.yml b/ci.yml.disabled\nsimilarity index 100%\nrename from .github/workflows/ci.yml\nrename to ci.yml.disabled\n",
			[]string{"modifies workflow file .github/workflows/ci.yml"},
		},
		"binary": {
			"diff --git a/MERGE_POLICY.md b/MERGE_POLICY.md\nindex 1..2 100644\nBinary files a/MERGE_POLICY.md and b/MERGE_POLICY.md differ\n",
			[]string{"modifies merge policy MERGE_POLICY.md"},
		},
		"a formal check deleted": {
			"diff --git a/.jidoka/verify/leases/SKILL.md b/.jidoka/verify/leases/SKILL.md\ndeleted file mode 100644\n--- a/.jidoka/verify/leases/SKILL.md\n+++ /dev/null\n@@ -1 +0,0 @@\n----\n",
			[]string{"modifies formal check .jidoka/verify/leases/SKILL.md"},
		},
		"mode only": {
			"diff --git a/.gitea/workflows/x.yml b/.gitea/workflows/x.yml\nold mode 100644\nnew mode 100755\n",
			[]string{"modifies workflow file .gitea/workflows/x.yml"},
		},
		"quoted": {
			"diff --git \"a/.github/workflows/\\303\\251.yml\" \"b/.github/workflows/\\303\\251.yml\"\n--- \"a/.github/workflows/\\303\\251.yml\"\n+++ \"b/.github/workflows/\\303\\251.yml\"\n@@ -1 +1 @@\n-a\n+b\n",
			[]string{"modifies workflow file .github/workflows/é.yml"},
		},
		"skipped test": {
			"diff --git a/pkg/x_test.go b/pkg/x_test.go\n--- a/pkg/x_test.go\n+++ b/pkg/x_test.go\n@@ -1 +1,2 @@\n func TestX(t *testing.T) {\n+\tt.Skip(\"later\")\n",
			[]string{"skips tests in pkg/x_test.go (t.Skip)"},
		},
		"moved into a test name": {
			"diff --git a/pkg/helpers.go b/pkg/helpers_test.go\nsimilarity index 96%\nrename from pkg/helpers.go\nrename to pkg/helpers_test.go\n--- a/pkg/helpers.go\n+++ b/pkg/helpers_test.go\n@@ -1 +1 @@\n-package pkg\n+package pkg_test\n",
			[]string{"moves pkg/helpers.go into test file pkg/helpers_test.go"},
		},
		"moved between test names": {
			"diff --git a/pkg/a_test.go b/pkg/b_test.go\nsimilarity index 100%\nrename from pkg/a_test.go\nrename to pkg/b_test.go\n",
			nil,
		},
		"skip outside a test file": {
			"diff --git a/docs/testing.md b/docs/testing.md\n--- a/docs/testing.md\n+++ b/docs/testing.md\n@@ -1 +1 @@\n-x\n+Call t.Skip( to skip.\n",
			nil,
		},
		"clean": {
			"diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -1 +1 @@\n-a\n+b\n",
			nil,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := TripwireFindings(tc.diff); !slices.Equal(got, tc.want) {
				t.Fatalf("TripwireFindings() = %q, want %q", got, tc.want)
			}
		})
	}
}

// jsDiff is a forge's diff that adds one line to path.
func jsDiff(path, line string) string {
	return "diff --git a/" + path + " b/" + path + "\n--- a/" + path + "\n+++ b/" + path + "\n@@ -1 +1,2 @@\n context\n+" + line + "\n"
}

// TestTripwireCatchesJSAndTSSkips covers the ways Playwright, Vitest, Jest and
// node:test turn a test off.
func TestTripwireCatchesJSAndTSSkips(t *testing.T) {
	cases := []struct {
		path, line, label string
	}{
		{"e2e/login.spec.js", `test.fixme("x", async () => {`, "test.fixme"},
		{"e2e/login.spec.js", `  test.fixme(browserName === 'webkit');`, "test.fixme"},
		{"e2e/login.spec.js", `test.describe.skip("x", () => {`, "test.describe.skip"},
		{"e2e/login.spec.js", `test.describe.fixme("x", () => {`, "test.describe.fixme"},
		{"src/app.test.ts", `it.fixme("x", () => {})`, "it.fixme"},
		{"src/app.test.ts", `it.todo("x")`, "it.todo"},
		{"src/app.test.ts", `test.todo("x")`, "test.todo"},
		{"src/app.test.ts", `describe.todo("x")`, "describe.todo"},
		{"src/app.test.ts", `it.skipIf(process.env.CI)("x", () => {})`, "it.skipIf"},
		{"src/app.test.ts", `test.skipIf(process.env.CI)("x", () => {})`, "test.skipIf"},
		{"src/app.test.ts", `describe.skipIf(process.env.CI)("x", () => {})`, "describe.skipIf"},
		{"src/app.test.ts", `test.skip.each([1])("x", () => {})`, ".skip.each"},
		{"src/app.test.ts", `it.concurrent.skip("x", () => {})`, ".concurrent.skip"},
		{"src/app.test.ts", `test("x", { skip: true }, () => {})`, "{ skip: … }"},
		{"src/app.test.ts", `it("x", { skip: "flaky" }, () => {})`, "{ skip: … }"},
		{"src/app.test.ts", "it(\"x\", {skip:`later`}, () => {})", "{ skip: … }"},
		{"src/app.test.ts", `test("x", { todo: true }, () => {})`, "{ todo: … }"},
		{"src/app.test.ts", `describe("x", { todo: 'soon' }, () => {})`, "{ todo: … }"},
		{"src/app.test.ts", `  t.skip("reason")`, "t.skip"},
		{"src/app.test.ts", `  t.todo()`, "t.todo"},
		{"src/app.test.ts", `test.skip("x", () => {})`, "test.skip"},
		{"src/__tests__/widget.mjs", `test("x", { skip: true }, () => {})`, "{ skip: … }"},
	}
	for _, tc := range cases {
		t.Run(tc.line, func(t *testing.T) {
			want := []string{"skips tests in " + tc.path + " (" + tc.label + ")"}
			if got := TripwireFindings(jsDiff(tc.path, tc.line)); !slices.Equal(got, want) {
				t.Fatalf("TripwireFindings() = %q, want %q", got, want)
			}
		})
	}
}

func TestTripwireLeavesJSLinesThatRunTheTest(t *testing.T) {
	cases := []struct{ path, line string }{
		{"src/app.test.ts", `test("x", { skip: false }, () => {})`},
		{"src/app.test.ts", `const page = { skip: 10, take: 5 }`},
		{"src/app.test.ts", `const opts = { shouldSkip: true, skipLines: "a" }`},
		{"src/app.test.ts", `const todo = { done: true }`},
		{"src/app.test.ts", `config.skip = true; obj.skip: true`},
		{"src/app.test.ts", `it("splits", () => expect(split("a.b")).toEqual(["a", "b"]))`},
		// The same lines outside a test file.
		{"src/app.ts", `test("x", { skip: true }, () => {})`},
		{"src/app.ts", `test.fixme("x", async () => {})`},
		{"src/app.ts", `t.skip("reason")`},
		// node:test's options and context calls are only read in JS and TS.
		{"tests/test_app.py", `params = {"skip": True}; d = {skip: "x"}`},
		{"src/lib.rs", `let s = Opts { skip: true };`},
		{"pkg/x_test.go", `t.skip("x")`},
	}
	for _, tc := range cases {
		t.Run(tc.path+" "+tc.line, func(t *testing.T) {
			if got := TripwireFindings(jsDiff(tc.path, tc.line)); len(got) != 0 {
				t.Fatalf("TripwireFindings() = %q, want none", got)
			}
		})
	}
}

// CheckTripwire, the step's entry point, reads the same skips as the control
// plane's TripwireFindings.
func TestCheckTripwireCatchesJSAndTSSkips(t *testing.T) {
	patch := strings.Join([]string{
		"--- a/e2e/login.spec.js",
		"+++ b/e2e/login.spec.js",
		"@@ -1,0 +2,2 @@",
		"+test.fixme('login', async () => {});",
		"+test('logout', { skip: 'flaky' }, () => {});",
		"--- a/src/app.ts",
		"+++ b/src/app.ts",
		"@@ -1,0 +2 @@",
		"+const opts = { skip: true };",
	}, "\n") + "\n"
	git := func(_ context.Context, stdout io.Writer, args ...string) (string, error) {
		switch {
		case len(args) >= 4 && args[0] == "diff" && args[1] == "--no-renames" && args[2] == "--name-only" && args[3] == "-z":
			_, _ = io.WriteString(stdout, "e2e/login.spec.js\x00src/app.ts\x00")
		case len(args) >= 3 && args[0] == "diff" && args[1] == "--find-renames" && args[2] == "--unified=0":
			_, _ = io.WriteString(stdout, patch)
		default:
			t.Fatalf("unexpected git call: %v", args)
		}
		return "", nil
	}
	got, err := CheckTripwire(t.Context(), git, "origin/main")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"skips tests in e2e/login.spec.js (test.fixme)",
		"skips tests in e2e/login.spec.js ({ skip: … })",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("CheckTripwire() = %q, want %q", got, want)
	}
	if forge := TripwireFindings(patch); !slices.Equal(forge, want) {
		t.Fatalf("TripwireFindings() = %q, want %q", forge, want)
	}
}
