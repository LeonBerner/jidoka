package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// blamePlane is a control plane with one job, whose pull request brought in the
// commits of byJob.
type blamePlane struct {
	jidokav1connect.UnimplementedJobServiceHandler
	*httptest.Server
	byJob []string
	err   error
	asked []*jidokav1.FindJobsByCommitRequest
}

func (p *blamePlane) FindJobsByCommit(_ context.Context, request *connect.Request[jidokav1.FindJobsByCommitRequest]) (*connect.Response[jidokav1.FindJobsByCommitResponse], error) {
	p.asked = append(p.asked, request.Msg)
	if p.err != nil {
		return nil, p.err
	}
	response, cost := &jidokav1.FindJobsByCommitResponse{}, 1.5
	for _, commit := range request.Msg.Commits {
		found := &jidokav1.CommitJobs{Commit: commit}
		if slices.Contains(p.byJob, commit) {
			found.PullRequests = []*jidokav1.JobPullRequest{{JobId: "j_1", Number: 31, Url: "https://github.com/owner/repo/pull/31"}}
			response.Jobs = []*jidokav1.FoundJob{{
				Job:     &jidokav1.Job{Id: "j_1", Title: "Retry the \x1b[2Jupload", CreatedBy: "ana", Pipeline: "default", CreatedAt: timestamppb.New(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))},
				Request: "Retry the upload.\n\x1b]0;title\x07It fails on a slow line.",
				Agents:  []*jidokav1.AgentRef{{Name: "builder", Options: &jidokav1.AgentOptions{Harness: new("claude"), Model: new("opus")}}, {Name: "fixer", Options: &jidokav1.AgentOptions{Harness: new("claude"), Model: new("opus")}}, {Name: "reviewer", Options: &jidokav1.AgentOptions{Harness: new("codex")}}},
				Route:   &jidokav1.RunRoute{Playbook: "bugfix", PlaybookTitle: "Fix a bug", Reason: "The upload fails."},
				CostUsd: &cost,
				Url:     "https://jidoka.example.com/#/jobs/j_1",
			}}
		}
		response.Commits = append(response.Commits, found)
	}
	return connect.NewResponse(response), nil
}

func serveBlame(t *testing.T) *blamePlane {
	t.Helper()
	plane := &blamePlane{}
	path, handler := jidokav1connect.NewJobServiceHandler(plane)
	mux := http.NewServeMux()
	mux.Handle("/api"+path, http.StripPrefix("/api", handler))
	plane.Server = httptest.NewServer(mux)
	t.Cleanup(plane.Close)
	return plane
}

type blamedClone struct {
	t         *testing.T
	directory string
}

func (c blamedClone) git(args ...string) string {
	c.t.Helper()
	command := exec.Command("git", args...)
	command.Dir = c.directory
	command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.test", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.test")
	output, err := command.CombinedOutput()
	if err != nil {
		c.t.Fatalf("git %v: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func (c blamedClone) write(lines ...string) {
	c.t.Helper()
	if err := os.WriteFile(filepath.Join(c.directory, "upload.go"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		c.t.Fatal(err)
	}
}

func (c blamedClone) commit(lines ...string) string {
	c.t.Helper()
	c.write(lines...)
	c.git("add", ".")
	c.git("commit", "--quiet", "-m", "A change")
	return c.git("rev-parse", "HEAD")
}

func newBlamedClone(t *testing.T) blamedClone {
	t.Helper()
	clone := blamedClone{t: t, directory: t.TempDir()}
	clone.git("init", "--quiet", "--initial-branch=main")
	clone.git("remote", "add", "origin", "git@github.com:owner/repo.git")
	return clone
}

func (c blamedClone) blame(plane *blamePlane, args ...string) (code int, stdout, stderr string) {
	c.t.Helper()
	var out, errOut bytes.Buffer
	args = append([]string{"blame", "--url", plane.URL, "--token", "reader", filepath.Join(c.directory, "upload.go")}, args...)
	code = Execute(c.t.Context(), args, strings.NewReader(""), &out, &errOut, "test")
	return code, out.String(), errOut.String()
}

func TestBlameNamesTheJobOfEachRangeOfLines(t *testing.T) {
	clone, plane := newBlamedClone(t), serveBlame(t)
	byHand := clone.commit("one", "two", "three", "four", "five")
	first := clone.commit("one", "TWO", "three", "four", "five")
	second := clone.commit("one", "TWO", "THREE", "four", "five")
	clone.write("one", "TWO", "THREE", "four", "FIVE")
	plane.byJob = []string{first, second}

	code, out, errOut := clone.blame(plane)
	if code != 0 {
		t.Fatalf("exit = %d: %s", code, errOut)
	}
	want := `1    no job found
2-3  j_1  #31  Retry the  [2Jupload
4    no job found
5    not committed yet

j_1
  Link:         https://jidoka.example.com/#/jobs/j_1
  Pull request: https://github.com/owner/repo/pull/31
  Started by:   ana on 2026-12-01
  Pipeline:     default
  Agents:       claude opus, codex
  Route:        Fix a bug: The upload fails.
  Cost:         $1.50
  Request:
    Retry the upload.
     ]0;title It fails on a slow line.
`
	if out != want {
		t.Errorf("output:\n%s\nwant:\n%s", out, want)
	}
	if len(plane.asked) != 1 || plane.asked[0].Repository != "owner/repo" || !slices.Equal(plane.asked[0].Commits, []string{byHand, first, second}) {
		t.Errorf("asked = %v, want each commit once", plane.asked)
	}
}

func TestBlamePrintsJSONForTheLinesAsked(t *testing.T) {
	clone, plane := newBlamedClone(t), serveBlame(t)
	clone.commit("one", "two", "three")
	job := clone.commit("one", "TWO", "three")
	clone.write("one", "TWO", "THREE")
	plane.byJob = []string{job}

	code, out, errOut := clone.blame(plane, "--json", "-L", "2,3", "--repo", "git.example.com/team/app")
	if code != 0 {
		t.Fatalf("exit = %d: %s", code, errOut)
	}
	var got struct {
		Repository string
		Lines      []struct {
			Start, End   int
			Commit       *string
			PullRequests []struct {
				JobID  string `json:"jobId"`
				Number int
			}
		}
		Jobs []struct {
			Job     struct{ ID, CreatedBy string }
			Request string
			CostUsd float64
		}
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v in %s", err, out)
	}
	if got.Repository != "git.example.com/team/app" || plane.asked[0].Repository != got.Repository {
		t.Errorf("repository = %q, asked %q", got.Repository, plane.asked[0].Repository)
	}
	if len(got.Lines) != 2 || got.Lines[0].Start != 2 || got.Lines[0].End != 2 || got.Lines[0].Commit == nil || *got.Lines[0].Commit != job || len(got.Lines[0].PullRequests) != 1 || got.Lines[0].PullRequests[0].JobID != "j_1" || got.Lines[0].PullRequests[0].Number != 31 {
		t.Errorf("lines = %+v, want line 2 from j_1", got.Lines)
	}
	if last := got.Lines[len(got.Lines)-1]; last.Start != 3 || last.Commit != nil || last.PullRequests == nil {
		t.Errorf("last = %+v, want line 3 with no commit and an empty list", last)
	}
	if len(got.Jobs) != 1 || got.Jobs[0].Job.ID != "j_1" || got.Jobs[0].Job.CreatedBy != "ana" || got.Jobs[0].CostUsd != 1.5 {
		t.Errorf("jobs = %+v", got.Jobs)
	}
}

func TestBlameAsksForManyCommitsInBatches(t *testing.T) {
	clone, plane := newBlamedClone(t), serveBlame(t)
	var stream strings.Builder
	var lines []string
	for i := range maxBlameCommits + 1 {
		lines = append(lines, fmt.Sprintf("line %d", i))
		text := strings.Join(lines, "\n") + "\n"
		fmt.Fprintf(&stream, "commit refs/heads/main\ncommitter F <f@example.test> %d +0000\ndata 1\nc\nM 100644 inline upload.go\ndata %d\n%s\n", 1700000000+i, len(text), text)
	}
	load := exec.Command("git", "-C", clone.directory, "fast-import", "--quiet")
	load.Stdin = strings.NewReader(stream.String())
	if output, err := load.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	clone.git("reset", "--quiet", "--hard", "main")
	if code, out, errOut := clone.blame(plane); code != 0 || out != fmt.Sprintf("1-%d  no job found\n", maxBlameCommits+1) {
		t.Fatalf("exit = %d: %s%s", code, out, errOut)
	}
	if len(plane.asked) != 2 || len(plane.asked[0].Commits) != maxBlameCommits || len(plane.asked[1].Commits) != 1 {
		t.Errorf("asked %d times, want %d commits and then 1", len(plane.asked), maxBlameCommits)
	}
}

func TestBlameNeverSaysNoJobWhenItCannotTell(t *testing.T) {
	clone, plane := newBlamedClone(t), serveBlame(t)
	clone.commit("one")
	clone.commit("one", "two")
	plane.err = connect.NewError(connect.CodeNotFound, errors.New("the repository has no job that you can read"))
	if code, out, errOut := clone.blame(plane); code == 0 || out != "" || !strings.Contains(errOut, "owner/repo: the repository has no job that you can read") {
		t.Errorf("not found: exit = %d: %s%s", code, out, errOut)
	}
	if code, _, errOut := clone.blame(plane, "-L", "9,9"); code == 0 || !strings.Contains(errOut, "has only 2 lines") {
		t.Errorf("lines past the end: exit = %d: %s", code, errOut)
	}
	clone.git("remote", "set-url", "origin", "https://ana:secret@/nowhere")
	if code, _, errOut := clone.blame(plane); code == 0 || !strings.Contains(errOut, "--repo") || strings.Contains(errOut, "secret") {
		t.Errorf("no repository: exit = %d: %s", code, errOut)
	}
	shallow := blamedClone{t: t, directory: t.TempDir()}
	shallow.git("clone", "--quiet", "--depth=1", "file://"+clone.directory, ".")
	asked := len(plane.asked)
	if code, _, errOut := shallow.blame(plane); code == 0 || !strings.Contains(errOut, "git fetch --unshallow") || len(plane.asked) != asked {
		t.Errorf("shallow clone: exit = %d: %s", code, errOut)
	}
}

func TestRemoteRepoReadsEveryFormOfRemote(t *testing.T) {
	github, own := forge.RepoRef{Host: "github.com", Owner: "owner", Name: "repo"}, forge.RepoRef{Host: "git.example.com", Owner: "team", Name: "app"}
	for remote, want := range map[string]forge.RepoRef{
		"git@github.com:owner/repo.git":                       github,
		"github.com:owner/repo":                               github,
		"https://github.com/owner/repo.git":                   github,
		"https://x-access-token:secret@github.com/owner/repo": github,
		"ssh://git@github.com/owner/repo.git":                 github,
		"ssh://git@git.example.com:2222/team/app.git":         own,
		"https://git.example.com:3000/team/app":               {Host: "git.example.com:3000", Owner: "team", Name: "app"},
	} {
		if got, err := remoteRepo(remote); err != nil || got != want {
			t.Errorf("remoteRepo(%q) = %v, %v; want %v", remote, got, err, want)
		}
	}
	for _, remote := range []string{"", "/srv/git/repo.git", "../owner/repo", "file:///srv/owner/repo", "https://github.com/owner"} {
		if got, err := remoteRepo(remote); err == nil {
			t.Errorf("remoteRepo(%q) = %v, want an error", remote, got)
		}
	}
}
