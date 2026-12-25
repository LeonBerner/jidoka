package ship

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

var testRepo = forge.RepoRef{Host: forge.GitHubHost, Owner: "o", Name: "r"}

func stepForge(state forge.PRState, head string, comments ...forge.PRComment) *forgetest.Step {
	if state == "" {
		return &forgetest.Step{}
	}
	if head == "" {
		head = "sha1"
	}
	return &forgetest.Step{PR: &forge.BranchPR{Number: 7, URL: "https://github.com/o/r/pull/7", State: state, HeadSHA: head, Comments: comments}}
}

func control(t *testing.T, review string) string {
	t.Helper()
	directory := t.TempDir()
	if review != "" {
		if err := os.WriteFile(filepath.Join(directory, contract.ReviewFile), []byte(review), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return directory
}

func readFile(t *testing.T, directory, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(directory, name))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(body))
}

const handedOverFile = "handed-over.json"

func handoffIn(t *testing.T, directory string) io.Writer {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(directory, handedOverFile), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return file
}

func handedOver(t *testing.T, directory string) *runnerv1.Ship {
	t.Helper()
	body := readFile(t, directory, handedOverFile)
	if body == "" {
		return nil
	}
	var request runnerv1.Ship
	if err := json.Unmarshal([]byte(body), &request); err != nil {
		t.Fatal(err)
	}
	return &request
}

const accepted = `{"verdict":"accepted","summary":"Fine.","findings":[]}`

func TestMergeHoldsAPullRequestWhoseHeadIsNotTheJudgedCommit(t *testing.T) {
	directory := control(t, accepted)
	writeGate(t, directory, `{"decision":"approve","risk":"low","reason":"Fine."}`)
	gh := stepForge(forge.PROpen, "pushedlater")
	if err := Merge(t.Context(), MergeOptions{Control: directory, Handoff: handoffIn(t, directory), Branch: "jidoka/j_1", AutoMerge: true, RequireGate: true, Head: "judged", Forge: gh, Repo: testRepo}); err != nil {
		t.Fatal(err)
	}
	request := handedOver(t, directory)
	if request == nil || request.Hold != ErrHeadMoved.Error() || request.Head != "pushedlater" {
		t.Fatalf("handed over %+v", request)
	}
	if result := readFile(t, directory, "result.md"); !strings.HasPrefix(result, "Left open: "+ErrHeadMoved.Error()) {
		t.Fatalf("result.md = %q", result)
	}
}

func TestMergeHandsAnAcceptedChangeToTheControlPlaneAndEnds(t *testing.T) {
	directory := control(t, accepted)
	gh := stepForge(forge.PROpen, "")
	if err := Merge(t.Context(), MergeOptions{Control: directory, Handoff: handoffIn(t, directory), Branch: "jidoka/j_1", AutoMerge: true, Forge: gh, Repo: testRepo}); err != nil {
		t.Fatal(err)
	}
	if request := handedOver(t, directory); request == nil || *request != (runnerv1.Ship{Verdict: runnerv1.ReviewAccepted, Head: "sha1"}) {
		t.Fatalf("handed over %+v", request)
	}
	if result := readFile(t, directory, "result.md"); result != "Merges once its checks pass: https://github.com/o/r/pull/7" {
		t.Fatalf("result.md = %q", result)
	}
	if len(gh.Calls) != 1 || gh.Calls[0] != "find jidoka/j_1" {
		t.Fatalf("calls = %q", gh.Calls)
	}
}

func TestMergeSaysWhyAPullRequestStaysOpenAndStillHandsItOver(t *testing.T) {
	for _, test := range []struct {
		name, review string
		autoMerge    bool
		want         runnerv1.Ship
		result       string
	}{
		{"auto-merge off", accepted, false, runnerv1.Ship{Verdict: runnerv1.ReviewAccepted, Hold: "auto-merge is off"}, "Left open: auto-merge is off."},
		{"revision needed", `{"verdict":"revision_needed","summary":"x"}`, true, runnerv1.Ship{Verdict: runnerv1.ReviewRevisionNeeded, Hold: "the review still asks for changes"}, "Left open: the review still asks for changes."},
		{"needs a person", `{"verdict":"human_decision_needed","summary":"Pick a database"}`, true, runnerv1.Ship{Verdict: runnerv1.ReviewHumanDecisionNeeded, Hold: "the review needs a person's decision: Pick a database"}, "Left open: the review needs a person's decision: Pick a database."},
		{"no review", "", true, runnerv1.Ship{Hold: contract.ErrNoReview.Error()}, "Left open: the review step wrote no review.json."},
		{"invalid review", `{"verdict":"maybe"}`, true, runnerv1.Ship{Hold: `review.json has an unknown verdict "maybe"`}, `Left open: review.json has an unknown verdict "maybe".`},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := control(t, test.review)
			gh := stepForge(forge.PROpen, "")
			if err := Merge(t.Context(), MergeOptions{Control: directory, Handoff: handoffIn(t, directory), Branch: "jidoka/j_1", AutoMerge: test.autoMerge, Forge: gh, Repo: testRepo}); err != nil {
				t.Fatal(err)
			}
			// The control plane still watches its checks, so a failed one fails the job.
			test.want.Head = "sha1"
			if request := handedOver(t, directory); request == nil || *request != test.want {
				t.Fatalf("handed over %+v, want %+v", request, test.want)
			}
			if result := readFile(t, directory, "result.md"); result != test.result+" https://github.com/o/r/pull/7" {
				t.Fatalf("result.md = %q", result)
			}
		})
	}
}

func TestMergeLeavesAForkedJobsPullRequestForAPerson(t *testing.T) {
	directory := control(t, accepted)
	if err := Merge(t.Context(), MergeOptions{Control: directory, Handoff: handoffIn(t, directory), Branch: "jidoka/j_1", Fork: true, Forge: stepForge(forge.PROpen, ""), Repo: testRepo}); err != nil {
		t.Fatal(err)
	}
	if result := readFile(t, directory, "result.md"); result != "Left open: a person merges the pull request of a forked job. https://github.com/o/r/pull/7" {
		t.Fatalf("result.md = %q", result)
	}
	if request := handedOver(t, directory); request == nil || Blocker(false, *request) != request.Hold {
		t.Fatalf("handed over %+v, want the control plane to keep its hold", request)
	}
}

func TestMergeReadsNoEarlierReview(t *testing.T) {
	for review, want := range map[string]string{
		"": contract.ErrNoReview.Error(),
		`{"verdict":"revision_needed","summary":"Not fixed."}`: "the review still asks for changes",
	} {
		directory := control(t, review)
		if err := os.Mkdir(filepath.Join(directory, "prompts"), 0o700); err != nil {
			t.Fatal(err)
		}
		for name, body := range map[string]string{
			contract.FirstReviewFile:   `{"verdict":"accepted","findings":[{"text":"x","addressed":true}]}`,
			contract.ReviewHistoryFile: `[{"step":"review","verdict":"accepted"}]`,
		} {
			if err := os.WriteFile(filepath.Join(directory, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := Merge(t.Context(), MergeOptions{Control: directory, Handoff: handoffIn(t, directory), Branch: "jidoka/j_1", AutoMerge: true, Forge: stepForge(forge.PROpen, ""), Repo: testRepo}); err != nil {
			t.Fatal(err)
		}
		if request := handedOver(t, directory); request == nil || request.Hold != want {
			t.Fatalf("handed over %+v, want it held because %s", request, want)
		}
	}
}

func TestMergeWithoutReviewNeedsTheFlag(t *testing.T) {
	directory := control(t, "")
	gh := stepForge(forge.PROpen, "")
	if err := Merge(t.Context(), MergeOptions{Control: directory, Handoff: handoffIn(t, directory), Branch: "jidoka/j_1", AutoMerge: true, WithoutReview: true, Forge: gh, Repo: testRepo}); err != nil {
		t.Fatal(err)
	}
	request := handedOver(t, directory)
	if request == nil || *request != (runnerv1.Ship{WithoutReview: true, Head: "sha1"}) || Blocker(true, *request) != "" {
		t.Fatalf("handed over %+v", request)
	}
}

func TestMergeDoesNothingWithoutAPullRequest(t *testing.T) {
	directory := control(t, accepted)
	gh := stepForge("", "")
	if err := Merge(t.Context(), MergeOptions{Control: directory, Handoff: handoffIn(t, directory), Branch: "jidoka/j_1", AutoMerge: true, Forge: gh, Repo: testRepo}); err != nil {
		t.Fatal(err)
	}
	if request := handedOver(t, directory); request != nil {
		t.Fatalf("handed over %+v", request)
	}
	if result := readFile(t, directory, "result.md"); result != "" {
		t.Fatalf("result.md = %q", result)
	}
}

func TestMergeRecordsAPullRequestAPersonAlreadySettled(t *testing.T) {
	for state, want := range map[forge.PRState]string{forge.PRMerged: "Merged: ", forge.PRClosed: "Closed without merging: "} {
		t.Run(string(state), func(t *testing.T) {
			directory := control(t, accepted)
			gh := stepForge(state, "")
			if err := Merge(t.Context(), MergeOptions{Control: directory, Handoff: handoffIn(t, directory), Branch: "jidoka/j_1", AutoMerge: true, Forge: gh, Repo: testRepo}); err != nil {
				t.Fatal(err)
			}
			if request := handedOver(t, directory); request != nil {
				t.Fatalf("handed over %+v", request)
			}
			if result := readFile(t, directory, "result.md"); result != want+"https://github.com/o/r/pull/7" {
				t.Fatalf("result.md = %q", result)
			}
		})
	}
}

func TestMergeFailsWhenGitHubCannotBeRead(t *testing.T) {
	directory := control(t, accepted)
	gh := &forgetest.Step{Err: errors.New("HTTP 502: Bad Gateway")}
	err := Merge(t.Context(), MergeOptions{Control: directory, Handoff: handoffIn(t, directory), Branch: "jidoka/j_1", AutoMerge: true, Forge: gh, Repo: testRepo})
	if err == nil || !strings.Contains(err.Error(), "Bad Gateway") {
		t.Fatalf("err = %v", err)
	}
}

func TestBlockerNeedsAutoMergeAndAnAcceptedReview(t *testing.T) {
	for _, test := range []struct {
		autoMerge bool
		request   runnerv1.Ship
		want      string
	}{
		{true, runnerv1.Ship{Verdict: runnerv1.ReviewAccepted}, ""},
		{false, runnerv1.Ship{Verdict: runnerv1.ReviewAccepted}, "auto-merge is off"},
		{true, runnerv1.Ship{Verdict: runnerv1.ReviewAccepted, Hold: "held"}, "held"},
		{true, runnerv1.Ship{WithoutReview: true}, ""},
		{true, runnerv1.Ship{}, contract.ErrNoReview.Error()},
		{true, runnerv1.Ship{Verdict: runnerv1.ReviewRevisionNeeded}, "the review still asks for changes"},
		{true, runnerv1.Ship{Verdict: runnerv1.ReviewHumanDecisionNeeded}, "the review needs a person's decision"},
		{true, runnerv1.Ship{Verdict: "maybe"}, "the review needs a person's decision"},
	} {
		if got := Blocker(test.autoMerge, test.request); got != test.want {
			t.Errorf("Blocker(%v, %+v) = %q, want %q", test.autoMerge, test.request, got, test.want)
		}
	}
}

func TestMergeWithoutAHandoffFails(t *testing.T) {
	directory := control(t, accepted)
	err := Merge(t.Context(), MergeOptions{Control: directory, Branch: "jidoka/j_1", AutoMerge: true, Forge: stepForge(forge.PROpen, ""), Repo: testRepo})
	if !errors.Is(err, ErrNoHandoff) {
		t.Fatalf("err = %v", err)
	}
}

func TestMergeHoldsAPullRequestWhoseFormalChecksDidNotPass(t *testing.T) {
	for _, test := range []struct {
		name, verification, hold string
	}{
		{"every check passed", `{"head":"sha1","checks":[{"name":"leases","result":"pass"}]}`, ""},
		{"no check touched", `{"head":"sha1","checks":[]}`, ""},
		{"a check failed", `{"head":"sha1","checks":[{"name":"leases","result":"pass"},{"name":"outbox-delivery","result":"fail","detail":"just verify-outbox failed: exit status 1"}]}`,
			"formal check outbox-delivery failed: just verify-outbox failed: exit status 1"},
		{"a check drifted", `{"head":"sha1","checks":[{"name":"outbox-delivery","result":"drift","detail":"engine/outbox.go changed since its sync_commit 4f2c9e1, and this change does not update the check"}]}`,
			"formal check outbox-delivery drifted: engine/outbox.go changed since its sync_commit 4f2c9e1, and this change does not update the check"},
		{"the checks ran on another commit", `{"head":"sha0","checks":[]}`, "the formal checks ran on sha0, not on the head sha1"},
		{"verify.json is not valid", `{"head":"sha1","checks":[{"name":"leases","result":"skipped"}]}`, `verify.json has an unknown result "skipped" for leases`},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := control(t, "")
			writeGate(t, directory, `{"decision":"approve","risk":"low","reason":"Fine."}`)
			write(t, filepath.Join(directory, contract.VerifyFile), test.verification)
			host := stepForge(forge.PROpen, "sha1")
			if err := Merge(t.Context(), MergeOptions{Control: directory, Handoff: handoffIn(t, directory), Branch: "jidoka/j_1", AutoMerge: true, WithoutReview: true, RequireGate: true, Head: "sha1", Forge: host, Repo: testRepo}); err != nil {
				t.Fatal(err)
			}
			request := handedOver(t, directory)
			if request == nil || request.Hold != test.hold || Blocker(true, *request) != test.hold {
				t.Fatalf("handed over %+v, want it held for %q", request, test.hold)
			}
			if test.hold != "" && !strings.Contains(host.PR.Comments[0].Body, "Left open: "+test.hold) {
				t.Fatalf("the merge gate's comment does not say why it stays open:\n%s", host.PR.Comments[0].Body)
			}
		})
	}
}

// A person can open a pull request from the job's branch into another base.
func TestMergeHandsOverOnlyThePullRequestIntoTheJobsBase(t *testing.T) {
	theirs := stepForge(forge.PROpen, "")
	theirs.Base = "release-2"
	directory := control(t, accepted)
	var log bytes.Buffer
	if err := Merge(t.Context(), MergeOptions{Control: directory, Handoff: handoffIn(t, directory), Branch: "jidoka/j_1", Base: "main", AutoMerge: true, Forge: theirs, Repo: testRepo, Log: &log}); err != nil {
		t.Fatal(err)
	}
	if request := handedOver(t, directory); request != nil || !strings.Contains(log.String(), "No pull request to merge") {
		t.Fatalf("handed over %+v with the log %q, want nothing handed over", request, log.String())
	}

	// The pull request that the job recorded is the job's after a person
	// changed its base.
	theirs.PR.Head = "jidoka/j_1"
	if err := Merge(t.Context(), MergeOptions{Control: directory, Handoff: handoffIn(t, directory), Branch: "jidoka/j_1", Base: "main", PR: 7, AutoMerge: true, Forge: theirs, Repo: testRepo}); err != nil {
		t.Fatal(err)
	}
	if request := handedOver(t, directory); request == nil || request.Head != "sha1" {
		t.Fatalf("handed over %+v, want the recorded pull request", request)
	}
}
