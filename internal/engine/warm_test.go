package engine

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

var warmHello = runnerv1.Hello{Harnesses: []string{"steps"}, WarmWorkspaces: true}

const warmSetup = "run: npm ci\nkey: [package-lock.json]\n"

func onMain(fake *forgetest.Forge, repo, commit string, files map[string]string) {
	fake.SetAccess(repo, forge.Access{DefaultBranch: "main"})
	fake.SetCommit(repo, commit, files)
	fake.SetBranch(repo, "main", commit)
}

func assignOn(t *testing.T, e *Engine, repo, name string, hello runnerv1.Hello) *runnerv1.RunRequest {
	t.Helper()
	job := newJob(t, e, jobstore.NewJob{Repo: repo, SourceKey: "warm:" + t.Name() + ":" + name})
	queueRuns(t, e)
	request, err := e.Assign(t.Context(), "runner-1", hello)
	if err != nil || request == nil || request.JobID != job.ID {
		t.Fatalf("request = %+v, err = %v; want a run of %s", request, err, job.ID)
	}
	return request
}

func TestAWarmKeyChangesWithTheSetupAndItsKeyFilesAlone(t *testing.T) {
	e := newEngine(t)
	fake := fakeForge(e)
	files := map[string]string{setupPath: "run: npm ci\nkey: [package-lock.json, go.sum]\n", "package-lock.json": "{}", "README.md": "Hello.\n"}
	keyAt := func(commit string, change map[string]string) string {
		t.Helper()
		maps.Copy(files, change)
		onMain(fake, "owner/repo", commit, files)
		warm := assignOn(t, e, "owner/repo", commit, warmHello).Warm
		if warm == nil || warm.Commit != commit || warm.Run != "npm ci" || !runnerv1.ValidWarmKey(warm.Key) {
			t.Fatalf("Warm at %s = %+v", commit, warm)
		}
		return warm.Key
	}

	first := keyAt("c1", nil)
	if key := keyAt("c2", map[string]string{"README.md": "Hello again.\n"}); key != first {
		t.Error("a commit that changes no key file changed the key")
	}
	lockfile := keyAt("c3", map[string]string{"package-lock.json": `{"lockfileVersion": 3}`})
	if lockfile == first {
		t.Error("a change to a key file kept the key")
	}
	added := keyAt("c4", map[string]string{"go.sum": "h1\n"})
	if added == lockfile {
		t.Error("adding a key file the setup lists kept the key")
	}
	edited := keyAt("c5", map[string]string{setupPath: "run: npm ci\nkey: [go.sum, package-lock.json]\n"})
	if edited == added {
		t.Error("a change to the setup file kept the key")
	}

	onMain(fake, "owner/other", "c5", files)
	if other := assignOn(t, e, "owner/other", "other", warmHello).Warm; other == nil || other.Key == edited {
		t.Errorf("Warm of another project = %+v, want a key of its own", other)
	}
}

func TestARunGoesOutWithoutWarmWhenItsSetupCannotBeRead(t *testing.T) {
	failing := func(context.Context, forge.RepoRef, string, []string) (string, map[string]string, error) {
		return "", nil, forge.Classify(forge.Transient, errors.New("the forge is down"))
	}
	for name, test := range map[string]struct {
		files map[string]string
		blobs func(context.Context, forge.RepoRef, string, []string) (string, map[string]string, error)
	}{
		"no setup file":          {files: map[string]string{"package-lock.json": "{}"}},
		"the forge fails":        {files: map[string]string{setupPath: warmSetup}, blobs: failing},
		"an unknown key":         {files: map[string]string{setupPath: "run: npm ci\nkeys: [package-lock.json]\n"}},
		"no run":                 {files: map[string]string{setupPath: "key: [package-lock.json]\n"}},
		"a key outside the repo": {files: map[string]string{setupPath: "run: npm ci\nkey: [../package-lock.json]\n"}},
		"an absolute key":        {files: map[string]string{setupPath: "run: npm ci\nkey: [/etc/passwd]\n"}},
		"not YAML":               {files: map[string]string{setupPath: "run: [npm ci\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEngine(t)
			fake := fakeForge(e)
			onMain(fake, "owner/repo", "c1", test.files)
			fake.BlobsFunc = test.blobs
			if warm := assignOn(t, e, "owner/repo", "run", warmHello).Warm; warm != nil {
				t.Errorf("Warm = %+v, want none", warm)
			}
		})
	}
}

func TestAReadThatTakesTooLongSendsTheRunWithoutWarm(t *testing.T) {
	e := newEngine(t)
	e.warmTimeout = 20 * time.Millisecond
	fake := fakeForge(e)
	onMain(fake, "owner/repo", "c1", map[string]string{setupPath: warmSetup})
	fake.BlobsFunc = func(ctx context.Context, _ forge.RepoRef, _ string, _ []string) (string, map[string]string, error) {
		select {
		case <-ctx.Done():
			return "", nil, ctx.Err()
		case <-time.After(10 * time.Second):
			return "", nil, errors.New("the read was never cut short")
		}
	}
	start := time.Now()
	if warm := assignOn(t, e, "owner/repo", "run", warmHello).Warm; warm != nil {
		t.Errorf("Warm = %+v, want none", warm)
	}
	if waited := time.Since(start); waited > 5*time.Second {
		t.Errorf("Assign waited %s for the setup", waited)
	}
}

func TestOnlyARunnerThatKeepsWarmWorkspacesGetsWarm(t *testing.T) {
	e := newEngine(t)
	fake := fakeForge(e)
	onMain(fake, "owner/repo", "c1", map[string]string{setupPath: warmSetup, "package-lock.json": "{}"})
	reads := 0
	fake.BlobsFunc = func(context.Context, forge.RepoRef, string, []string) (string, map[string]string, error) {
		reads++
		return "", nil, errors.New("read")
	}
	if warm := assignOn(t, e, "owner/repo", "cold", runnerv1.Hello{Harnesses: []string{"steps"}}).Warm; warm != nil || reads != 0 {
		t.Errorf("a runner without warm workspaces got Warm %+v after %d reads, want none and no read", warm, reads)
	}
	fake.BlobsFunc = nil
	if warm := assignOn(t, e, "owner/repo", "warm", warmHello).Warm; warm == nil || warm.Commit != "c1" {
		t.Errorf("a runner that keeps warm workspaces got Warm %+v, want one at c1", warm)
	}
}

func TestAnEvalJobsRunGoesOutWithoutWarm(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(quickPipeline, "rules")))
	fake := fakeForge(e)
	onMain(fake, "owner/repo", "c1", map[string]string{setupPath: warmSetup, "package-lock.json": "{}"})
	candidate, err := e.Candidate(sourcesWith(candidatePipeline, "candidate rules"))
	if err != nil {
		t.Fatal(err)
	}
	job := newEvalJob(t, e, candidate.Snapshot)
	queueRuns(t, e)
	request, err := e.Assign(t.Context(), "runner-1", warmHello)
	if err != nil || request == nil || request.JobID != job.ID {
		t.Fatalf("request = %+v, err = %v; want a run of %s", request, err, job.ID)
	}
	if request.Warm != nil {
		t.Errorf("the eval job's run got Warm %+v, want none", request.Warm)
	}
	if warm := assignOn(t, e, "owner/repo", "live", warmHello).Warm; warm == nil || warm.Commit != "c1" {
		t.Errorf("a job with no base got Warm %+v, want one at c1", warm)
	}
}

func TestAForkedJobsRunStartsAtItsCommitAndDiffsAgainstTheBaseBranch(t *testing.T) {
	e := newEngine(t)
	e.AutoMerges = autoMerging(true)
	onMain(fakeForge(e), "owner/repo", "c1", map[string]string{setupPath: warmSetup, "package-lock.json": "{}"})
	fork := newJob(t, e, jobstore.NewJob{ForkOf: "j_first", BaseSHA: evalBase})
	queueRuns(t, e)
	request, err := e.Assign(t.Context(), "runner-1", warmHello)
	if err != nil || request == nil || request.JobID != fork.ID {
		t.Fatalf("request = %+v, err = %v; want a run of %s", request, err, fork.ID)
	}
	if request.StartSHA != evalBase || request.BaseSHA != "" || request.Vars["auto_merge"] != "false" {
		t.Errorf("start %q, base %q, auto_merge %q; want the run to start at %s, with no base commit and no merge", request.StartSHA, request.BaseSHA, request.Vars["auto_merge"], evalBase)
	}
	if request.Warm == nil || request.Warm.Commit != "c1" {
		t.Errorf("Warm = %+v, want one at c1", request.Warm)
	}
}
