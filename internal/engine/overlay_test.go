package engine

import (
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func skillWith(description string) string {
	return "---\nname: core\ndescription: " + description + "\n---\nSee [the playbook](playbooks/fix.md).\n"
}

// overlaid is a factory whose project owner/repo, the one newJob uses,
// overlays the shared rules and the core skill.
func overlaid(projectRules string) map[string]string {
	files := sourcesWith(quickPipeline, "Shared rules.\n")
	files["skills/core/SKILL.md"] = skillWith("Shared.")
	files["skills/core/playbooks/fix.md"] = "Fix it.\n"
	files["projects/owner/repo/prompts/rules.md"] = projectRules
	files["projects/owner/repo/skills/core/SKILL.md"] = "---\nname: core\ndescription: The project's.\n---\nWork as this project does.\n"
	return files
}

func newJobOn(t *testing.T, e *Engine, repo string) jobstore.Job {
	t.Helper()
	job, _, err := e.Store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", Repo: repo, Title: "Title", Body: "THE REQUEST", Agent: "default", CreatedBy: "alice", SourceKey: "key:" + t.Name() + repo})
	if err != nil {
		t.Fatal(err)
	}
	return job
}

// assignEach assigns every queued run and returns the requests by job.
func assignEach(t *testing.T, e *Engine, count int) map[string]*runnerv1.RunRequest {
	t.Helper()
	requests := map[string]*runnerv1.RunRequest{}
	for range count {
		request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}})
		if err != nil || request == nil {
			t.Fatalf("request = %+v, err = %v", request, err)
		}
		requests[request.JobID] = request
	}
	return requests
}

func TestARunCarriesTheOverlayOfItsProjectAlone(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, overlaid("Project rules.\n")))
	onA := newJob(t, e, "api")
	onB := newJobOn(t, e, "owner/other")
	queueRuns(t, e)
	requests := assignEach(t, e, 2)

	a := requests[onA.ID].Files
	if a["prompts/rules.md"] != "Shared rules.\n\nProject rules.\n" {
		t.Errorf("project A's rules = %q, want the shared rules and then its own", a["prompts/rules.md"])
	}
	if !strings.Contains(a["skills/core/SKILL.md"], "description: The project's.") {
		t.Errorf("project A's core skill = %q, want its own", a["skills/core/SKILL.md"])
	}
	if _, ok := a["skills/core/playbooks/fix.md"]; ok {
		t.Error("project A's run carries a file of the shared skill its own replaced")
	}

	b := requests[onB.ID].Files
	if b["prompts/rules.md"] != "Shared rules.\n" || b["skills/core/SKILL.md"] != skillWith("Shared.") || b["skills/core/playbooks/fix.md"] != "Fix it.\n" {
		t.Errorf("project B's run does not carry the shared files alone: %v", b)
	}

	for _, files := range []map[string]string{a, b} {
		for path := range files {
			if !runnerv1.FilePath.MatchString(path) {
				t.Errorf("a run carries %s, which is not a path a runner writes", path)
			}
		}
	}
}

func TestARunKeepsTheOverlayItWasQueuedWith(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, overlaid("Project rules one.\n")))
	before := newJob(t, e, "before")
	queueRuns(t, e)

	e.Reload(loadSources(t, overlaid("Project rules two.\n")), 5*time.Minute, 0, "bot-two", false, 0, e.Forges)
	after := newJob(t, e, "after")
	queueRuns(t, e)

	requests := assignEach(t, e, 2)
	for job, want := range map[string]string{
		before.ID: "Shared rules.\n\nProject rules one.\n",
		after.ID:  "Shared rules.\n\nProject rules two.\n",
	} {
		if got := requests[job].Files["prompts/rules.md"]; got != want {
			t.Errorf("job %s ran with rules %q, want %q", job, got, want)
		}
	}
}
