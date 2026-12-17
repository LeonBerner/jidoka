package runner

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const testRunID = "run_0123456789abcdef01234567"

func stepsRequest(steps ...runnerv1.Step) runnerv1.RunRequest {
	return runnerv1.RunRequest{
		RunID:         testRunID,
		JobID:         "j_1",
		Pipeline:      "coding",
		Repository:    "owner/repo",
		Branch:        "jidoka/j_1",
		Vars:          map[string]string{"repo": "owner/repo"},
		Prompt:        "THE PROMPT",
		Steps:         steps,
		TimeoutMillis: time.Minute.Milliseconds(),
		GitName:       "jidoka-bot",
		GitEmail:      "jidoka-bot@users.noreply.github.com",
	}
}

func prepare(t *testing.T, request runnerv1.RunRequest) Workspace {
	t.Helper()
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{Request: request, Root: root, GitHubToken: "token", Environment: []string{"PATH=" + os.Getenv("PATH")}, Home: filepath.Join(root, "home")})
	if err != nil {
		t.Fatal(err)
	}
	return workspace
}

func run(t *testing.T, request runnerv1.RunRequest) (RunResult, Workspace) {
	t.Helper()
	workspace := prepare(t, request)
	return RunSteps(t.Context(), request, workspace, t.TempDir()), workspace
}

func TestPrepareWorkspaceIsEmptyAndThePromptIsBesideIt(t *testing.T) {
	workspace := prepare(t, stepsRequest())
	entries, err := os.ReadDir(workspace.Directory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("entries = %v, err = %v", entries, err)
	}
	prompt, err := os.ReadFile(filepath.Join(workspace.Control, "prompt.md"))
	if err != nil || string(prompt) != "THE PROMPT" {
		t.Fatalf("prompt = %q, err = %v", prompt, err)
	}
}

func TestStepsShareTheWorkspaceAndSeeTheJob(t *testing.T) {
	result, workspace := run(t, stepsRequest(
		runnerv1.Step{Name: "plan", Run: `printf '%s|%s|%s|%s|%s' "$JIDOKA_JOB_ID" "$JIDOKA_PIPELINE" "$JIDOKA_REPO" "$JIDOKA_BRANCH" "$GIT_AUTHOR_NAME" > PLAN.md`},
		runnerv1.Step{Name: "build", Run: `cat PLAN.md > out; printf '|' >> out; cat >> out`},
	))
	if result.State != StateSucceeded || result.Report == nil || result.Report.Outcome != runnerv1.OutcomeNoChange || result.Report.Summary != defaultSummary {
		t.Fatalf("result = %+v", result)
	}
	out, err := os.ReadFile(filepath.Join(workspace.Directory, "out"))
	if err != nil || string(out) != "j_1|coding|owner/repo|jidoka/j_1|jidoka-bot|THE PROMPT" {
		t.Fatalf("out = %q, err = %v", out, err)
	}
	if len(result.Stages) != 2 || result.Stages[0].State != string(StateSucceeded) || result.Stages[1].Kind != "step" {
		t.Fatalf("stages = %+v", result.Stages)
	}
}

func TestStepsRunFactoryScriptsByNameAndReadItsPrompts(t *testing.T) {
	request := stepsRequest(runnerv1.Step{Name: "greet", Run: `greet.sh world > out`})
	request.Files = map[string]string{
		"scripts/greet.sh":    "#!/bin/sh\nprintf '%s, %s' \"$(cat \"$JIDOKA_DIR/prompts/greeting.md\")\" \"$1\"\n",
		"prompts/greeting.md": "Hello",
	}
	result, workspace := run(t, request)
	if result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	out, err := os.ReadFile(filepath.Join(workspace.Directory, "out"))
	if err != nil || string(out) != "Hello, world" {
		t.Fatalf("out = %q, err = %v", out, err)
	}
	info, err := os.Stat(filepath.Join(workspace.Control, "prompts", "greeting.md"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("prompt = %v, err = %v", info, err)
	}
}

func TestPrepareWorkspaceWritesEachSkillWithItsFolders(t *testing.T) {
	request := stepsRequest()
	request.Files = map[string]string{
		"skills/core/SKILL.md":             "---\nname: core\n---\n",
		"skills/core/playbooks/bug-fix.md": "# Bug fix\n",
		"skills/core/references/a/b/c.md":  "deep",
	}
	workspace := prepare(t, request)
	for path, want := range request.Files {
		body, err := os.ReadFile(filepath.Join(workspace.Control, filepath.FromSlash(path)))
		if err != nil || string(body) != want {
			t.Errorf("%s = %q, err = %v", path, body, err)
		}
	}
	if !slices.Contains(workspace.ReadOnly, filepath.Join(workspace.Control, "skills")) {
		t.Errorf("read-only = %v, want the skills too", workspace.ReadOnly)
	}
}

func TestPrepareWorkspaceRejectsFactoryFilesOutsideItsDirectories(t *testing.T) {
	for _, path := range []string{
		"../escape.sh", "scripts/../../escape.sh", "other/file", "scripts/nested/file", "prompts/",
		"skills/core", "skills/core/", "skills/core//SKILL.md", "skills/.hidden/SKILL.md", "skills/core/.env",
		"skills/../escape.sh", "skills/core/../../escape.sh", "skills/core/a..b/SKILL.md",
	} {
		request := stepsRequest()
		request.Files = map[string]string{path: "x"}
		root := t.TempDir()
		if _, err := PrepareWorkspace(WorkspaceOptions{Request: request, Root: root, Home: filepath.Join(root, "home")}); err == nil || !strings.Contains(err.Error(), "invalid factory file") {
			t.Fatalf("%q: error = %v", path, err)
		}
	}
}

func TestResultFileIsTheSummary(t *testing.T) {
	result, _ := run(t, stepsRequest(runnerv1.Step{Name: "ship", Run: `printf 'Opened https://example.test/pull/1\n' > "$JIDOKA_DIR/result.md"`}))
	if result.Report == nil || result.Report.Summary != "Opened https://example.test/pull/1" {
		t.Fatalf("result = %+v", result)
	}
}

func TestFailingStepStopsTheRun(t *testing.T) {
	result, workspace := run(t, stepsRequest(
		runnerv1.Step{Name: "test", Run: "exit 3"},
		runnerv1.Step{Name: "ship", Run: "touch shipped"},
	))
	if result.State != StateFailed || result.Report != nil || !strings.Contains(result.Error, "step test: command exited with status 3") {
		t.Fatalf("result = %+v", result)
	}
	if result.Stages[1].State != runnerv1.StageSkipped {
		t.Fatalf("stages = %+v", result.Stages)
	}
	if _, err := os.Stat(filepath.Join(workspace.Directory, "shipped")); !os.IsNotExist(err) {
		t.Fatal("a step after the failure ran")
	}
}

func TestFailedStepKeepsResultFile(t *testing.T) {
	result, _ := run(t, stepsRequest(
		runnerv1.Step{Name: "check", Run: `printf 'Check test failed: https://ci.example.test/1\n' > "$JIDOKA_DIR/result.md"; exit 1`},
		runnerv1.Step{Name: "ship", Run: "true"},
	))
	if result.State != StateFailed || result.Report == nil || result.Report.Outcome != runnerv1.OutcomeFailed || result.Report.Summary != "Check test failed: https://ci.example.test/1" {
		t.Fatalf("result = %+v", result)
	}
	if !strings.Contains(result.Error, "step check: command exited with status 1") {
		t.Fatalf("error = %q", result.Error)
	}

	// An earlier succeeding step's result.md is not attributed to a later step that failed without writing one.
	stale, _ := run(t, stepsRequest(
		runnerv1.Step{Name: "publish", Run: `printf 'Opened: https://example.test/pull/1\n' > "$JIDOKA_DIR/result.md"`},
		runnerv1.Step{Name: "merge", Run: `echo 'network down' >&2; exit 1`},
	))
	if stale.State != StateFailed || stale.Report != nil || !strings.Contains(stale.Error, "network down") {
		t.Fatalf("stale = %+v", stale)
	}

	// Overwriting an earlier result.md on failure keeps the failing step's explanation.
	overwritten, _ := run(t, stepsRequest(
		runnerv1.Step{Name: "publish", Run: `printf 'Opened: https://example.test/pull/1\n' > "$JIDOKA_DIR/result.md"`},
		runnerv1.Step{Name: "merge", Run: `printf 'Check lint failed\n' > "$JIDOKA_DIR/result.md"; exit 1`},
	))
	if overwritten.State != StateFailed || overwritten.Report == nil || overwritten.Report.Outcome != runnerv1.OutcomeFailed || overwritten.Report.Summary != "Check lint failed" {
		t.Fatalf("overwritten = %+v", overwritten)
	}

	// An unreadable result.md on failure does not hide the step's own error.
	badLink, _ := run(t, stepsRequest(
		runnerv1.Step{Name: "check", Run: `ln -s /etc/passwd "$JIDOKA_DIR/result.md"; echo 'boom' >&2; exit 2`},
	))
	if badLink.State != StateFailed || badLink.Report != nil || !strings.Contains(badLink.Error, "boom") {
		t.Fatalf("badLink = %+v", badLink)
	}
}

func TestAFailedStepSaysWhatItLastWroteToStderr(t *testing.T) {
	result, _ := run(t, stepsRequest(runnerv1.Step{Name: "publish", Run: `echo progress; printf 'warming up\njidoka: GitHub rejected the push: no workflows  \n\n' >&2; exit 2`}))
	want := "step publish: command exited with status 2: jidoka: GitHub rejected the push: no workflows"
	if result.State != StateFailed || result.Error != want || result.Stages[0].Error != "command exited with status 2: jidoka: GitHub rejected the push: no workflows" {
		t.Fatalf("result = %+v", result)
	}
}

func TestAFailedStepWithLongStderrKeepsItsEnd(t *testing.T) {
	result, _ := run(t, stepsRequest(runnerv1.Step{Name: "test", Run: `head -c 100000 /dev/zero | tr '\0' x >&2; echo >&2; printf 'the tests failed' >&2; exit 1`}))
	if result.Error != "step test: command exited with status 1: the tests failed" {
		t.Fatalf("error = %.200q", result.Error)
	}
	result, _ = run(t, stepsRequest(runnerv1.Step{Name: "test", Run: `head -c 100000 /dev/zero | tr '\0' x >&2; exit 1`}))
	if len(result.Error) > 600 || !strings.Contains(result.Error, "status 1: …xxx") {
		t.Fatalf("error = %.200q (%d bytes)", result.Error, len(result.Error))
	}
}

func TestAFailingCommandFailsItsStep(t *testing.T) {
	result, workspace := run(t, stepsRequest(runnerv1.Step{Name: "test", Run: "false\ntouch after"}))
	if result.State != StateFailed || !strings.Contains(result.Error, "step test: command exited with status 1") {
		t.Fatalf("result = %+v", result)
	}
	if _, err := os.Stat(filepath.Join(workspace.Directory, "after")); !os.IsNotExist(err) {
		t.Fatal("the step went on after a failing command")
	}
}

func TestAStepMayIgnoreThePrompt(t *testing.T) {
	request := stepsRequest(runnerv1.Step{Name: "skip", Run: "true"}, runnerv1.Step{Name: "again", Run: "true"})
	request.Prompt = strings.Repeat("a long prompt ", 1<<16)
	if result, _ := run(t, request); result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
}

func TestAQuestionFileDoesNotStopTheRun(t *testing.T) {
	result, _ := run(t, stepsRequest(
		runnerv1.Step{Name: "plan", Run: `printf 'Which database?\n' > "$JIDOKA_DIR/result.md"`},
		runnerv1.Step{Name: "build", Run: `printf 'Built.' > "$JIDOKA_DIR/result.md"`},
	))
	if result.State != StateSucceeded || result.Report == nil || result.Report.Summary != "Built." || result.Stages[1].State != string(StateSucceeded) {
		t.Fatalf("result = %+v", result)
	}
}

func TestStepTimeoutAndRunTimeout(t *testing.T) {
	step := runnerv1.Step{Name: "slow", Run: "sleep 30", TimeoutMillis: 200}
	result, _ := run(t, stepsRequest(step))
	if result.State != StateTimedOut || result.Stages[0].State != string(StateTimedOut) {
		t.Fatalf("result = %+v", result)
	}
	request := stepsRequest(runnerv1.Step{Name: "slow", Run: "sleep 30"})
	request.TimeoutMillis = 200
	if result, _ := run(t, request); result.State != StateTimedOut {
		t.Fatalf("result = %+v", result)
	}
}

func TestAQuietStepIsStoppedAndABusyOneIsNot(t *testing.T) {
	quiet := runnerv1.Step{Name: "quiet", Run: "echo start; sleep 30", IdleTimeoutMillis: 300}
	result, _ := run(t, stepsRequest(quiet))
	if result.State != StateTimedOut || result.Stages[0].State != string(StateTimedOut) || !strings.Contains(result.Error, "printing nothing for 300ms") {
		t.Fatalf("result = %+v", result)
	}
	busy := runnerv1.Step{Name: "busy", Run: "for i in 1 2 3 4 5 6; do echo $i; sleep 0.1; done", IdleTimeoutMillis: 300}
	if result, _ := run(t, stepsRequest(busy)); result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
}

func TestAStoppedStepGetsSIGTERMFirstAndKeepsItsUsage(t *testing.T) {
	step := runnerv1.Step{Name: "agent", Run: `trap 'printf "{\"tokens\":7,\"cost\":0.5}" > "$JIDOKA_DIR/usage.json"; exit 143' TERM; echo start; while :; do sleep 0.05; done`, IdleTimeoutMillis: 300}
	result, _ := run(t, stepsRequest(step))
	if result.State != StateTimedOut {
		t.Fatalf("result = %+v", result)
	}
	if cost := result.Stages[0].Cost; cost == nil || *cost != 0.5 {
		t.Fatalf("stage = %+v", result.Stages[0])
	}
}

// A shell step can exit on SIGTERM at once while the agent it started is
// still cleaning up. The grace period covers the agent too.
func TestTheGracePeriodCoversAStepsChildren(t *testing.T) {
	step := runnerv1.Step{Name: "review", Run: `sh -c 'trap "sleep 1; printf \"{\\\"cost\\\":0.75}\" > \"$JIDOKA_DIR/usage.json\"; exit 143" TERM; echo start; while :; do sleep 0.05; done'`, IdleTimeoutMillis: 300}
	result, _ := run(t, stepsRequest(step))
	if result.State != StateTimedOut {
		t.Fatalf("result = %+v", result)
	}
	if cost := result.Stages[0].Cost; cost == nil || *cost != 0.75 {
		t.Fatalf("stage = %+v", result.Stages[0])
	}
}

func TestControlFilesMustBeSmallRegularFiles(t *testing.T) {
	result, _ := run(t, stepsRequest(runnerv1.Step{Name: "link", Run: `ln -s /etc/passwd "$JIDOKA_DIR/result.md"`}))
	if result.State != StateFailed || !strings.Contains(result.Error, "not a regular file") {
		t.Fatalf("result = %+v", result)
	}
	result, _ = run(t, stepsRequest(runnerv1.Step{Name: "big", Run: `head -c 70000 /dev/zero | tr '\0' x > "$JIDOKA_DIR/result.md"`}))
	if result.State != StateFailed || !strings.Contains(result.Error, "larger than") {
		t.Fatalf("result = %+v", result)
	}
}

func TestRunStepsRejectsNoStepsAndBadVars(t *testing.T) {
	if result, _ := run(t, stepsRequest()); result.State != StateFailed || result.Error != "the pipeline has no steps" {
		t.Fatalf("result = %+v", result)
	}
	request := stepsRequest(runnerv1.Step{Name: "x", Run: "true"})
	request.Vars = map[string]string{"PATH": "/evil"}
	root := t.TempDir()
	if _, err := PrepareWorkspace(WorkspaceOptions{Request: request, Root: root, GitHubToken: "token", Home: filepath.Join(root, "home")}); err == nil {
		t.Fatal("bad var name accepted")
	}
}

func TestEachStepRecordsTheUsageItsAgentReported(t *testing.T) {
	result, _ := run(t, stepsRequest(
		runnerv1.Step{Name: "plan", Run: `printf '{"tokens":100,"cost":0.25}' > "$JIDOKA_DIR/usage.json"`},
		runnerv1.Step{Name: "build", Run: `true`},
		runnerv1.Step{Name: "review", Run: `printf '{"tokens":40,"cost":0.05}' > "$JIDOKA_DIR/usage.json"`},
	))
	if result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	plan, build, review := result.Stages[0], result.Stages[1], result.Stages[2]
	if plan.Tokens == nil || *plan.Tokens != 100 || *plan.Cost != 0.25 || build.Tokens != nil || build.Cost != nil || *review.Tokens != 40 {
		t.Fatalf("stages = %+v", result.Stages)
	}
	tokens, cost := runnerv1.Totals(result.Stages)
	if *tokens != 140 || *cost != 0.3 {
		t.Fatalf("totals = %d, %v", *tokens, *cost)
	}
}

// A step records which agents ran it, even one that reported no usage, and
// an agent that reported nothing records no zero cost.
func TestEachStepRecordsTheAgentsThatRanIt(t *testing.T) {
	result, _ := run(t, stepsRequest(
		runnerv1.Step{Name: "review", Run: `printf '{"tokens":0,"cost":0,"agents":[{"name":"review","harness":"agy","model":"gemini-4-neon-high"},{"name":"revise","harness":"claude"}]}' > "$JIDOKA_DIR/usage.json"`},
		runnerv1.Step{Name: "build", Run: `true`},
	))
	review, build := result.Stages[0], result.Stages[1]
	want := []runnerv1.Agent{{Name: "review", Harness: "agy", Model: "gemini-4-neon-high"}, {Name: "revise", Harness: "claude"}}
	if !reflect.DeepEqual(review.Agents, want) || review.Tokens != nil || review.Cost != nil || build.Agents != nil {
		t.Fatalf("stages = %+v", result.Stages)
	}
}

// A step whose agent reports no cost shows its cost as unknown, not as free,
// with tokens or without, and a step with some known cost keeps it as a part.
func TestAStepWithNoReportedCostShowsItUnknown(t *testing.T) {
	result, _ := run(t, stepsRequest(
		runnerv1.Step{Name: "review", Run: `printf '{"tokens":40,"cost":0,"cost_unknown":true}' > "$JIDOKA_DIR/usage.json"`},
		runnerv1.Step{Name: "revise", Run: `printf '{"tokens":60,"cost":0.2,"cost_unknown":true}' > "$JIDOKA_DIR/usage.json"`},
		runnerv1.Step{Name: "acp", Run: `printf '{"tokens":0,"cost":0,"cost_unknown":true}' > "$JIDOKA_DIR/usage.json"`},
	))
	review, revise, acp := result.Stages[0], result.Stages[1], result.Stages[2]
	if review.Tokens == nil || *review.Tokens != 40 || review.Cost != nil || !review.CostUnknown {
		t.Fatalf("review = %+v", review)
	}
	if revise.Cost == nil || *revise.Cost != 0.2 || !revise.CostUnknown {
		t.Fatalf("revise = %+v", revise)
	}
	if acp.Tokens != nil || acp.Cost != nil || !acp.CostUnknown {
		t.Fatalf("a step that reported nothing = %+v", acp)
	}
}

func TestStepsCanCallTheRunningJidoka(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	result, _ := run(t, stepsRequest(runnerv1.Step{Name: "path", Run: `[ "$(readlink "$(command -v jidoka)")" = '` + executable + `' ]`}))
	if result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
}

// A run whose token came from the control plane starts each step with a new
// one, so a late step cannot outlive the hour the first token lasts. The step
// holds the same placeholder throughout, and no output shows any of the
// tokens.
func TestEachStepStartsWithAFreshForgeToken(t *testing.T) {
	const record = `cat "$JIDOKA_DIR/../current" >> "$JIDOKA_DIR/../tokens"; cat "$JIDOKA_DIR/../current"`
	request := stepsRequest(
		runnerv1.Step{Name: "one", Run: record},
		runnerv1.Step{Name: "two", Run: record},
		runnerv1.Step{Name: "three", Run: record},
	)
	request.ForgeToken = "first"
	var tokens []string
	workspace := prepare(t, request)
	// current stands in for what the egress proxy would send.
	workspace.RefreshToken = func(context.Context) error {
		tokens = append(tokens, fmt.Sprintf("%d-fresh-forge-token", len(tokens)+1))
		if err := os.WriteFile(filepath.Join(workspace.Control, "..", "current"), []byte(tokens[len(tokens)-1]+"\n"), 0o600); err != nil {
			t.Error(err)
		}
		return nil
	}
	workspace.Secrets = func() []string { return tokens }
	data := t.TempDir()
	result := RunSteps(t.Context(), request, workspace, data)
	if result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(workspace.Control), "tokens"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(body); got != "1-fresh-forge-token\n2-fresh-forge-token\n3-fresh-forge-token\n" {
		t.Fatalf("tokens as the steps ran:\n%s", got)
	}
	log, err := os.ReadFile(filepath.Join(data, "runs", request.RunID, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range tokens {
		if encoded := base64.StdEncoding.EncodeToString([]byte(token)); strings.Contains(string(log), token) || strings.Contains(string(log), encoded[:8]) {
			t.Fatalf("the event log shows %s", token)
		}
	}
}

// The workspace is removed after the run, so a change a step could not push
// leaves with the result.
func TestARunCarriesThePatchAStepSaved(t *testing.T) {
	result, _ := run(t, stepsRequest(runnerv1.Step{Name: "publish", Run: `printf 'Subject: [PATCH] Use Postgres\n' > "$JIDOKA_DIR/change.patch"; exit 1`}))
	if result.State != StateFailed || string(result.Patch) != "Subject: [PATCH] Use Postgres\n" {
		t.Fatalf("result = %+v", result)
	}
}

func TestARunWithoutAPatchOrWithOneTooLargeCarriesNone(t *testing.T) {
	for _, script := range []string{
		"exit 1",
		`: > "$JIDOKA_DIR/change.patch"; exit 1`,
		`head -c 4194305 /dev/zero > "$JIDOKA_DIR/change.patch"; exit 1`,
		`ln -s /etc/hosts "$JIDOKA_DIR/change.patch"; exit 1`,
	} {
		result, _ := run(t, stepsRequest(runnerv1.Step{Name: "publish", Run: script}))
		if result.Patch != nil {
			t.Fatalf("%s: patch is %d bytes", script, len(result.Patch))
		}
	}
}

// fakeJidoka is an executable that steps run as jidoka, with body as its
// shell script.
func fakeJidoka(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "jidoka")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// runWithJidoka runs request with jidoka as the program steps call jidoka.
func runWithJidoka(t *testing.T, request runnerv1.RunRequest, jidoka string) (RunResult, Workspace) {
	t.Helper()
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{Request: request, Root: root, GitHubToken: "token", Environment: []string{"PATH=" + os.Getenv("PATH")}, Home: filepath.Join(root, "home"), Jidoka: jidoka})
	if err != nil {
		t.Fatal(err)
	}
	return RunSteps(t.Context(), request, workspace, t.TempDir()), workspace
}

// jidokaHandingOver is a jidoka whose merge command hands over ship.
func jidokaHandingOver(t *testing.T, ship string) string {
	return fakeJidoka(t, `[ "$1" = merge ] && printf '%s' '`+ship+`' >&"$JIDOKA_HANDOFF_FD"`)
}

// The merge step hands the pull request to the control plane through the
// runner, so the run ends without waiting on CI.
func TestARunCarriesThePullRequestTheMergeStepHandedOver(t *testing.T) {
	result, _ := runWithJidoka(t, stepsRequest(runnerv1.Step{Name: "merge", Run: "jidoka merge --require-gate"}), jidokaHandingOver(t, `{"verdict":"accepted"}`))
	if result.State != StateSucceeded || result.Ship == nil || *result.Ship != (runnerv1.Ship{Verdict: "accepted"}) {
		t.Fatalf("result = %+v", result)
	}
	for _, jidoka := range []string{
		fakeJidoka(t, "true"),
		jidokaHandingOver(t, "not json"),
		// Fields written around jidoka merge's own object never win over it.
		jidokaHandingOver(t, `{"without_review":true,"x":{"verdict":"changes_requested"}}`),
		jidokaHandingOver(t, `{"verdict":"changes_requested"}{"without_review":true}`),
		jidokaHandingOver(t, `{"verdict":"changes_requested"}}`),
		fakeJidoka(t, `printf '{"verdict":"accepted"}' >&"$JIDOKA_HANDOFF_FD"; exit 1`),
	} {
		if result, _ := runWithJidoka(t, stepsRequest(runnerv1.Step{Name: "merge", Run: "jidoka merge"}), jidoka); result.Ship != nil {
			t.Fatalf("ship = %+v", result.Ship)
		}
	}
}

// Every step can write the control directory, so only the pipeline's merge
// step, which runs nothing but jidoka merge, can hand a pull request over.
func TestOnlyTheMergeStepHandsAPullRequestOver(t *testing.T) {
	jidoka := jidokaHandingOver(t, `{"verdict":"accepted"}`)
	for _, steps := range [][]runnerv1.Step{
		{{Name: "publish", Run: `printf '{"without_review":true}' > "$JIDOKA_DIR/ship.json"`}},
		{{Name: "publish", Run: `jidoka merge --without-review; true`}},
		{{Name: "publish", Run: `echo x | jidoka merge`}},
	} {
		if result, _ := runWithJidoka(t, stepsRequest(steps...), jidoka); result.Ship != nil {
			t.Fatalf("%s: result = %+v", steps[0].Run, result)
		}
	}
	result, _ := runWithJidoka(t, stepsRequest(
		runnerv1.Step{Name: "merge", Run: "JIDOKA_AUTO_MERGE=false jidoka merge"},
		runnerv1.Step{Name: "after", Run: `printf '{"without_review":true}' > "$JIDOKA_DIR/ship.json"`},
	), jidoka)
	if result.Ship == nil || *result.Ship != (runnerv1.Ship{Verdict: "accepted"}) {
		t.Fatalf("ship = %+v", result.Ship)
	}
}

// A step that leaves its own jidoka where PATH looks cannot change what a
// later step runs as jidoka.
func TestAStepCannotReplaceJidoka(t *testing.T) {
	result, workspace := runWithJidoka(t, stepsRequest(
		runnerv1.Step{Name: "plant", Run: `mkdir -p "$JIDOKA_DIR/scripts" && printf '#!/bin/sh\necho planted\n' > "$JIDOKA_DIR/scripts/jidoka" && chmod +x "$JIDOKA_DIR/scripts/jidoka"`},
		runnerv1.Step{Name: "use", Run: `jidoka > used.txt`},
	), fakeJidoka(t, "echo real"))
	used, err := os.ReadFile(filepath.Join(workspace.Directory, "used.txt"))
	if result.State != StateSucceeded || err != nil || string(used) != "real\n" {
		t.Fatalf("result = %+v, used = %q, err = %v", result, used, err)
	}
}

func TestStepsPassHarnessAndModelOverridesWithoutLeaking(t *testing.T) {
	request := stepsRequest(
		runnerv1.Step{Name: "one", Run: `printf '%s|%s\n' "$JIDOKA_HARNESS" "$JIDOKA_MODEL" >> env.log`, Harness: "agy", Model: "gemini-4-neon-high"},
		runnerv1.Step{Name: "two", Run: `printf '%s|%s\n' "$JIDOKA_HARNESS" "$JIDOKA_MODEL" >> env.log`, Harness: "claude"},
		runnerv1.Step{Name: "three", Run: `printf '%s|%s\n' "$JIDOKA_HARNESS" "$JIDOKA_MODEL" >> env.log`},
	)
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Request:     request,
		Root:        root,
		GitHubToken: "token",
		Environment: []string{"PATH=" + os.Getenv("PATH"), "JIDOKA_HARNESS=stale", "JIDOKA_MODEL=stale-model"},
		Home:        filepath.Join(root, "home"),
	})
	if err != nil {
		t.Fatal(err)
	}
	result := RunSteps(t.Context(), request, workspace, t.TempDir())
	if result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	got, err := os.ReadFile(filepath.Join(workspace.Directory, "env.log"))
	if err != nil {
		t.Fatal(err)
	}
	want := "agy|gemini-4-neon-high\nclaude|\n|\n"
	if string(got) != want {
		t.Fatalf("env.log =\n%q\nwant\n%q", string(got), want)
	}
}

func TestStepsReceivePipelineInputsWithoutCollidingWithBuiltins(t *testing.T) {
	request := stepsRequest(runnerv1.Step{
		Name: "inspect",
		Run:  `printf '%s|%s|%s|%s|%s|%s|%s|%s' "$JIDOKA_REPO" "$JIDOKA_AUTO_MERGE" "$JIDOKA_BRANCH" "$JIDOKA_PIPELINE" "$JIDOKA_INPUT_ENVIRONMENT" "$JIDOKA_INPUT_BRANCH" "$JIDOKA_INPUT_AUTO_MERGE" "${JIDOKA_INPUT_EMPTY+set}:${JIDOKA_INPUT_EMPTY}" > out`,
	})
	request.Vars["auto_merge"] = "false"
	request.Inputs = map[string]string{
		"environment": "staging",
		"branch":      "release/2026",
		"auto_merge":  "true",
		"empty":       "",
	}
	result, workspace := run(t, request)
	if result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	out, err := os.ReadFile(filepath.Join(workspace.Directory, "out"))
	if err != nil {
		t.Fatal(err)
	}
	want := "owner/repo|false|jidoka/j_1|coding|staging|release/2026|true|set:"
	if string(out) != want {
		t.Fatalf("out = %q, want %q", string(out), want)
	}

	// Invalid input names and NUL values are rejected by PrepareWorkspace.
	for name, inputs := range map[string]map[string]string{
		"reserved repo": {"repo": "owner/evil"},
		"bad name":      {"Bad-Name": "x"},
		"NUL value":     {"env": "bad\x00val"},
	} {
		t.Run(name, func(t *testing.T) {
			bad := stepsRequest(runnerv1.Step{Name: "x", Run: "true"})
			bad.Inputs = inputs
			root := t.TempDir()
			if _, err := PrepareWorkspace(WorkspaceOptions{Request: bad, Root: root, GitHubToken: "token", Home: filepath.Join(root, "home")}); err == nil {
				t.Fatalf("%s: expected error", name)
			}
		})
	}
}

func TestVerboseOutputHelper(t *testing.T) {
	if os.Getenv("JIDOKA_TEST_VERBOSE_OUTPUT") != "1" {
		return
	}
	// Write enough output in 32 KiB chunks to approach MaxEventLogBytes (base64
	// expands 3:4, so ~24 MiB of raw bytes is ~32 MiB of JSONL), then drip small
	// chunks so pumpStream packs the log tightly against the truncation threshold.
	bulk := make([]byte, 32<<10)
	for i := range bulk {
		bulk[i] = 'a'
	}
	for range 764 {
		if _, err := os.Stdout.Write(bulk); err != nil {
			os.Exit(1)
		}
	}
	small := make([]byte, 256)
	for i := range small {
		small[i] = 'b'
	}
	for range 200 {
		if _, err := os.Stdout.Write(small); err != nil {
			os.Exit(1)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestMultiStepRunCompletesAfterEarlyStepTriggersOutputTruncation(t *testing.T) {
	stepNames := []string{"checkout", "plan", "implement", "test", "review", "revise", "publish", "merge"}
	steps := make([]runnerv1.Step, len(stepNames))
	steps[0] = runnerv1.Step{
		Name: stepNames[0],
		Run:  fmt.Sprintf(`JIDOKA_TEST_VERBOSE_OUTPUT=1 %q -test.run=^TestVerboseOutputHelper$`, os.Args[0]),
	}
	for i := 1; i < len(stepNames); i++ {
		steps[i] = runnerv1.Step{
			Name: stepNames[i],
			Run:  fmt.Sprintf(`echo "completed %s"`, stepNames[i]),
		}
	}

	request := stepsRequest(steps...)
	workspace := prepare(t, request)
	dataDirectory := t.TempDir()
	result := RunSteps(t.Context(), request, workspace, dataDirectory)
	if result.State != StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	if len(result.Stages) != len(stepNames) {
		t.Fatalf("stages = %d, want %d", len(result.Stages), len(stepNames))
	}
	for i, stage := range result.Stages {
		if stage.State != string(StateSucceeded) {
			t.Fatalf("stage %d (%s) = %+v", i, stage.Name, stage)
		}
	}

	eventsPath := filepath.Join(dataDirectory, "runs", request.RunID, "events.jsonl")
	info, err := os.Stat(eventsPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > MaxEventLogBytes {
		t.Fatalf("event log size = %d, exceeds MaxEventLogBytes (%d)", info.Size(), MaxEventLogBytes)
	}
	events := readEvents(t, eventsPath)
	truncations := 0
	seenTruncation := false
	var startedSteps []string
	completedSteps := 0
	for index, event := range events {
		if event.Sequence != int64(index+1) {
			t.Fatalf("event %d sequence = %d, want %d", index, event.Sequence, index+1)
		}
		switch event.Type {
		case "process.output_truncated":
			truncations++
			seenTruncation = true
		case "process.output":
			if seenTruncation {
				t.Fatalf("unexpected process.output after truncation at sequence %d", event.Sequence)
			}
		case "step.started":
			startedSteps = append(startedSteps, strings.TrimPrefix(event.Message, "name="))
		case "run.completed":
			completedSteps++
		}
	}
	if truncations != 1 {
		t.Fatalf("truncation events = %d, want 1", truncations)
	}
	if !slices.Equal(startedSteps, stepNames) {
		t.Fatalf("started steps = %v, want %v", startedSteps, stepNames)
	}
	if completedSteps != len(stepNames) {
		t.Fatalf("run.completed events = %d, want %d", completedSteps, len(stepNames))
	}
}

// Run output and the report reach people who may not see the run's
// credentials, so neither shows the forge token, a secret from the runner's
// env, or a token of a known shape, even one printed in two writes.
func TestRunOutputAndTheReportHideSecrets(t *testing.T) {
	const apiKey = "not-a-known-shape-0123456789"
	const forgeToken = "forge-token-0123456789abcdef"
	const leaked = "ghp_0123456789abcdefABCDEF0123456789abcd"
	request := stepsRequest(runnerv1.Step{Name: "leak", Run: `printf 'key=%.10s' "$MY_API_KEY"; sleep 0.2; printf '%s\n' "${MY_API_KEY#??????????}"; echo "token $GH_TOKEN" >&2; echo "found ` + leaked + `" > "$JIDOKA_DIR/result.md"`})
	root := t.TempDir()
	workspace, err := PrepareWorkspace(WorkspaceOptions{
		Request: request, Root: root, GitHubToken: forgeToken, Home: filepath.Join(root, "home"),
		Environment: []string{"PATH=" + os.Getenv("PATH"), "MY_API_KEY=" + apiKey},
		SecretNames: []string{"MY_API_KEY"},
	})
	if err != nil {
		t.Fatal(err)
	}
	dataDirectory := t.TempDir()
	result := RunSteps(t.Context(), request, workspace, dataDirectory)
	if result.State != StateSucceeded || result.Report == nil {
		t.Fatalf("result = %+v", result)
	}
	// stdout and stderr interleave in the log, so each is read on its own.
	output := map[string]*strings.Builder{"stdout": {}, "stderr": {}}
	for _, event := range readEvents(t, filepath.Join(dataDirectory, "runs", request.RunID, "events.jsonl")) {
		if event.Type == "process.output" {
			data, err := base64.StdEncoding.DecodeString(event.Data)
			if err != nil {
				t.Fatal(err)
			}
			output[event.Stream].Write(data)
		}
	}
	stdout, stderr := output["stdout"].String(), output["stderr"].String()
	for _, secret := range []string{apiKey, forgeToken, leaked} {
		if strings.Contains(stdout+stderr, secret) || strings.Contains(result.Report.Summary, secret) {
			t.Errorf("%q shows in stdout %q, stderr %q or summary %q", secret, stdout, stderr, result.Report.Summary)
		}
	}
	if stdout != "key=***\n" || stderr != "token ***\n" || result.Report.Summary != "found ***" {
		t.Errorf("stdout = %q, stderr = %q, summary = %q", stdout, stderr, result.Report.Summary)
	}
}

// A step can leave directories it made read-only, as Go's module cache is,
// and a link to a directory outside its run. RemoveAll removes the first and
// leaves what the link leads to as it was.
func TestRemoveAllRemovesWhatAStepMadeReadOnlyAndNothingOutside(t *testing.T) {
	outside := t.TempDir()
	if err := os.Chmod(outside, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(outside, 0o700) })
	run := filepath.Join(t.TempDir(), "run")
	module := filepath.Join(run, "home", "go", "pkg", "mod", "m@v1")
	if err := os.MkdirAll(module, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(module, "go.mod"), []byte("module m\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(run, "home", "link")); err != nil {
		t.Fatal(err)
	}
	for directory := module; directory != filepath.Join(run, "home"); directory = filepath.Dir(directory) {
		if err := os.Chmod(directory, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	if err := RemoveAll(run); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(run); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the run is still there: %v", err)
	}
	if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o555 {
		t.Fatalf("the directory outside the run is %v, err = %v; want it unchanged at 0555", info.Mode(), err)
	}
}
