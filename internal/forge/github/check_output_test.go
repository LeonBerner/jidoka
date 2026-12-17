package github

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
)

var actionsCheck = forge.Check{Name: "test", State: forge.CheckFail, Link: "https://github.com/owner/repo/actions/runs/5/job/99"}

// jobLog is a log as GitHub Actions writes it. Nothing in it names a step, and
// "Build" ends and the cleanup starts within seconds that "Run tests" has too.
const jobLog = "\ufeff2026-12-17T00:11:46.4581750Z Current runner version: '2.338.2'\n" +
	"2026-12-17T00:12:03.9000000Z ##[group]Run go build ./...\n" +
	"2026-12-17T00:12:04.0100000Z built\n" +
	"2026-12-17T00:12:04.1000000Z ##[group]Run go test ./...\n" +
	"2026-12-17T00:12:04.1100000Z ##[endgroup]\n" +
	"2026-12-17T00:20:40.7132620Z \x1b[31m--- FAIL: TestAdd\x1b[0m\n" +
	"2026-12-17T00:20:40.7134650Z     token ghs_short1 refused\n" +
	"2026-12-17T00:20:40.8018450Z ##[error]Process completed with exit code 1.\n" +
	"2026-12-17T00:20:40.8223410Z Post job cleanup.\n" +
	"2026-12-17T00:20:41.1763150Z [command]/usr/bin/git version\n"

func setFailedJob(github *fakegh.GitHub, log string) {
	github.SetJob(99, log,
		map[string]any{"name": "Build", "conclusion": "success", "started_at": "2026-12-17T00:12:03Z", "completed_at": "2026-12-17T00:12:04Z"},
		map[string]any{"name": "Run tests", "conclusion": "failure", "started_at": "2026-12-17T00:12:04Z", "completed_at": "2026-12-17T00:20:40Z"},
		map[string]any{"name": "Upload", "conclusion": "skipped", "started_at": "2026-12-17T00:20:40Z", "completed_at": "2026-12-17T00:20:40Z"},
	)
}

func TestCheckOutputOfAnActionsJobIsItsFailedSteps(t *testing.T) {
	github := fakegh.Install(t, "bot")
	setFailedJob(github, jobLog)
	github.SetCheckRun(99, map[string]any{"name": "test"},
		map[string]any{"path": "add_test.go", "start_line": 7, "annotation_level": "failure", "title": "TestAdd", "message": "got 3"},
		map[string]any{"path": ".github", "start_line": 86, "annotation_level": "failure", "title": "", "message": "Process completed with exit code 1."},
	)
	output, err := New(nil).CheckOutput(t.Context(), repo, 7, actionsCheck)
	if err != nil {
		t.Fatal(err)
	}
	first, last := strings.Index(jobLog, "2026-12-17T00:12:04.1000000Z"), strings.Index(jobLog, "2026-12-17T00:20:40.8223410Z")
	if want := strings.ReplaceAll(jobLog[first:last], "ghs_short1", "***"); output.Log != want || output.Step != "Run tests" || output.Truncated {
		t.Errorf("step %q, truncated %t, log:\n%s\nwant:\n%s", output.Step, output.Truncated, output.Log, want)
	}
	want := []forge.Annotation{
		{Path: "add_test.go", Line: 7, Level: forge.AnnotationFailure, Message: "TestAdd: got 3"},
		{Level: forge.AnnotationFailure, Message: "Process completed with exit code 1."},
	}
	if !slices.Equal(output.Annotations, want) {
		t.Errorf("annotations = %+v, want %+v", output.Annotations, want)
	}
}

func TestCheckOutputWorksOnAnOlderGH(t *testing.T) {
	github := fakegh.Install(t, "bot")
	setFailedJob(github, strings.NewReplacer("\x1b[31m", "", "\x1b[0m", "").Replace(jobLog))
	github.FailOn("--allow-escape-sequences", "unknown flag: --allow-escape-sequences")
	if output, err := New(nil).CheckOutput(t.Context(), repo, 7, actionsCheck); err != nil || !strings.Contains(output.Log, "--- FAIL: TestAdd") {
		t.Fatalf("CheckOutput = %+v, %v", output, err)
	}
}

func TestCheckOutputOfALongLogIsItsEnd(t *testing.T) {
	github := fakegh.Install(t, "bot")
	noise := strings.Repeat("2026-12-17T00:12:05.0000000Z "+strings.Repeat("x", 970)+"\n", 5<<10)
	setFailedJob(github, strings.Replace(jobLog, "2026-12-17T00:20:40.7132620Z", noise+"2026-12-17T00:20:40.7132620Z", 1))
	output, err := New(nil).CheckOutput(t.Context(), repo, 7, actionsCheck)
	if err != nil || !output.Truncated || output.Step != "Run tests" || len(output.Log) > 4<<20 || !strings.HasSuffix(output.Log, "##[error]Process completed with exit code 1.\n") {
		t.Fatalf("CheckOutput = step %q, truncated %t, %d bytes, %v", output.Step, output.Truncated, len(output.Log), err)
	}
}

func TestCheckOutputOfAnotherAppsCheckIsItsSummaryAndAnnotations(t *testing.T) {
	github := fakegh.Install(t, "bot")
	github.SetBranchPR("jidoka/j_1", 7, "OPEN", false)
	github.SetCheckRun(12, map[string]any{"name": "scan", "details_url": "https://ci.example.test/other"})
	github.SetCheckRun(13, map[string]any{"name": "scan", "details_url": "https://ci.example.test/2", "output": map[string]any{"title": "1 problem", "summary": "Unsafe call", "text": nil}},
		map[string]any{"path": "main.go", "start_line": 3, "annotation_level": "warning", "message": "unsafe"})
	output, err := New(nil).CheckOutput(t.Context(), repo, 7, forge.Check{Name: "scan", Link: "https://ci.example.test/2"})
	if err != nil || output.Summary != "1 problem\n\nUnsafe call" || output.Log != "" ||
		!slices.Equal(output.Annotations, []forge.Annotation{{Path: "main.go", Line: 3, Level: forge.AnnotationWarning, Message: "unsafe"}}) {
		t.Fatalf("CheckOutput = %+v, %v", output, err)
	}
}

// What was read before a failure still comes back.
func TestCheckOutputKeepsTheAnnotationsWhenTheLogIsGone(t *testing.T) {
	github := fakegh.Install(t, "bot")
	github.SetCheckRun(99, nil, map[string]any{"path": "main.go", "start_line": 3, "annotation_level": "failure", "message": "broken"})
	output, err := New(nil).CheckOutput(t.Context(), repo, 7, actionsCheck)
	if !forge.IsNotFound(err) || errors.Is(err, forge.ErrNoCheckOutput) || len(output.Annotations) != 1 {
		t.Fatalf("CheckOutput = %+v, %v", output, err)
	}
}

// Steps that share a second are told apart by the lines that start them, and a
// script's own group that looks like one hides nothing.
func TestCheckOutputTellsStepsInOneSecondApart(t *testing.T) {
	step := func(name, conclusion string) map[string]any {
		return map[string]any{"name": name, "conclusion": conclusion, "started_at": "2026-12-17T00:12:04Z", "completed_at": "2026-12-17T00:12:04Z"}
	}
	line := func(text string) string { return "2026-12-17T00:12:04.1000000Z " + text + "\n" }
	earlier := line("##[group]Run echo hi") + line("hi")
	lint := line("##[group]Run make lint") + line("a.go:1: the real failure") + line("##[group]Run summary") + line("##[error]exit 1")
	later := line("##[group]Run upload") + line("##[error]no files")
	github := fakegh.Install(t, "bot")
	github.SetJob(99, earlier+lint+later, step("Set up job", "success"), step("Greet", "success"), step("Skipped", "skipped"), step("Lint", "failure"), step("Upload", "failure"))
	output, err := New(nil).CheckOutput(t.Context(), repo, 7, actionsCheck)
	if err != nil || output.Step != "Lint" || output.Log != lint {
		t.Fatalf("CheckOutput = step %q, %v, log:\n%s\nwant:\n%s", output.Step, err, output.Log, lint)
	}
}

func TestCheckOutputFindsFailuresPastAPageOfWarnings(t *testing.T) {
	github := fakegh.Install(t, "bot")
	setFailedJob(github, jobLog)
	var annotations []map[string]any
	for range 100 {
		annotations = append(annotations, map[string]any{"path": "a.go", "start_line": 1, "annotation_level": "warning", "message": "unused"})
	}
	github.SetCheckRun(99, nil, append(annotations, map[string]any{"path": "b.go", "start_line": 2, "annotation_level": "failure", "message": "broken"})...)
	output, err := New(nil).CheckOutput(t.Context(), repo, 7, actionsCheck)
	if err != nil || len(output.Annotations) != 101 || output.Annotations[100].Message != "broken" {
		t.Fatalf("CheckOutput = %d annotations, %v", len(output.Annotations), err)
	}
}
