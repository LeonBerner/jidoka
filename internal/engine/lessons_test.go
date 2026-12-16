package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/lessons"
	lessonstore "github.com/LeonBerner/jidoka/internal/lessons/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// lessonsPipeline is a lessons pass, as the engine sees one: a step whose
// whole command is jidoka lessons plan, and no merge step.
func lessonsPipeline() factory.Pipeline {
	return factory.Pipeline{Name: "lessons", Steps: []runnerv1.Step{
		{Name: "checkout", Run: "checkout.sh"}, {Name: "group", Run: "jidoka agent lessons-group"},
		{Name: "plan", Run: "jidoka lessons plan"}, {Name: "propose", Run: "jidoka lessons pr"},
	}}
}

type lessonsWorld struct {
	e     *Engine
	fake  *forgetest.Forge
	store *lessonstore.Store
	jobs  int
	pass  int
}

// newLessonsWorld is an engine with a lessons store, on which alice may start
// jobs and nobody else may.
func newLessonsWorld(t *testing.T) *lessonsWorld {
	t.Helper()
	db := databasetest.OpenSQLite(t)
	runStore := runstore.New(db)
	store := jobstore.New(db, runStore)
	kept := lessonstore.New(db)
	e := New(Options{
		Store:        store,
		Runs:         runStore,
		Snapshots:    factory.NewStore(db, store),
		Fleet:        fleet.New(db, runStore),
		Factory:      &factory.Factory{Pipelines: map[string]factory.Pipeline{"default": testPipeline(), "lessons": lessonsPipeline()}},
		RunTimeout:   time.Hour,
		Handle:       "jidoka-bot",
		Lessons:      kept,
		MayStartJobs: func(_ context.Context, login string) (bool, error) { return login == "alice", nil },
	})
	return &lessonsWorld{e: e, fake: fakeForge(e), store: kept}
}

// merged runs a job on repo whose pull request merges an hour ago, after
// alice commented on it and, unless followed is false, the agent pushed a
// commit.
func (w *lessonsWorld) merged(t *testing.T, repo, comment string, followed bool) {
	t.Helper()
	w.jobs++
	ctx := t.Context()
	job, _, err := w.e.Store.CreateJob(ctx, jobstore.NewJob{Source: "api", Repo: repo, Title: "T", Body: "R", Agent: "default", CreatedBy: "alice", SourceKey: fmt.Sprintf("job:%d", w.jobs)})
	if err != nil {
		t.Fatal(err)
	}
	request := assignRun(t, w.e)
	number := w.jobs
	at := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	w.fake.SetPR(repo, job.Branch(), &forge.PR{Number: number, Merged: true, MergeSHA: "m", OpenedAt: at.Add(-2 * time.Hour), ChangedAt: at})
	w.fake.SetReviewComments(repo, number, forge.ReviewComment{Account: forge.Account{Login: "alice"}, Body: comment, URL: fmt.Sprintf("https://github.com/%s/pull/%d#discussion_r1", repo, number), At: at.Add(-30 * time.Minute)})
	commit := at.Add(-40 * time.Minute)
	if followed {
		commit = at.Add(-20 * time.Minute)
	}
	w.fake.SetCommits(repo, number, forge.Commit{SHA: fmt.Sprintf("c%d", number), Login: "jidoka-bot[bot]", Bot: true, At: commit})
	if err := w.e.Complete(ctx, request.RunID, succeed("pr_ready", "Opened")); err != nil {
		t.Fatal(err)
	}
	advance(t, w.e, job.ID)
	if got := state(t, w.e, job.ID); got != jobs.Done {
		t.Fatalf("merged job is %s", got)
	}
}

// run runs one lessons pass. Its agent puts every piece of new evidence in
// the one lesson the input holds, or a new one, unless stated, which says the
// factory already states it. The pass opens a pull request when it proposes
// anything. It returns the pass's job and the input its run carried.
func (w *lessonsWorld) run(t *testing.T, stated bool) (jobstore.Job, lessons.Input) {
	t.Helper()
	w.pass++
	ctx := t.Context()
	pass, _, err := w.e.Store.CreateJob(ctx, jobstore.NewJob{Source: "api", Repo: "owner/factory", Title: "Lessons", Body: "Learn.", Agent: "lessons", CreatedBy: "alice", SourceKey: fmt.Sprintf("pass:%d", w.pass), Vars: map[string]string{"min_merged_jobs": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	request := assignRun(t, w.e)
	var input lessons.Input
	if err := json.Unmarshal([]byte(request.Files[runnerv1.LessonsInputFile]), &input); err != nil {
		t.Fatalf("the pass's input: %v", err)
	}
	group := lessons.Group{Statement: "Wrap errors with context.", Change: lessons.Rule, Stated: stated}
	for _, lesson := range input.Lessons {
		if lesson.State == lessons.Candidate {
			group.Lesson = lesson.ID
		}
	}
	for _, each := range input.Evidence {
		group.Evidence = append(group.Evidence, each.ID)
	}
	plan := lessons.Plan(input, []lessons.Group{group}, pass.ID, time.Now())
	completion := succeed("no_change", "No lesson qualified in this pass.")
	if len(plan.Proposed) > 0 {
		w.fake.SetPR("owner/factory", pass.Branch(), &forge.PR{Number: 1000 + w.pass, OpenedAt: time.Now()})
		completion = succeed("pr_ready", "Opened")
	}
	groups, _ := json.Marshal([]lessons.Group{group})
	completion.LessonGroups = string(groups)
	if err := w.e.Complete(ctx, request.RunID, completion); err != nil {
		t.Fatal(err)
	}
	return pass, input
}

func (w *lessonsWorld) lessons(t *testing.T, state lessons.State) []lessons.Lesson {
	t.Helper()
	found, err := w.store.Lessons(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestThreeJobsWithOneCorrectionAcrossTwoPassesProposeOneLesson(t *testing.T) {
	w := newLessonsWorld(t)
	w.merged(t, "owner/repo", "Wrap the error with what failed.", true)
	w.merged(t, "owner/repo", "Wrap this error too.", true)
	w.merged(t, "owner/repo", "Nice.", false)
	if _, input := w.run(t, false); len(input.Evidence) != 2 {
		t.Fatalf("first pass read %d corrections, want the two a commit followed: %+v", len(input.Evidence), input.Evidence)
	}
	if proposed, candidates := w.lessons(t, lessons.Proposed), w.lessons(t, lessons.Candidate); len(proposed) != 0 || len(candidates) != 1 {
		t.Fatalf("two jobs: proposed %+v, candidates %+v", proposed, candidates)
	}
	w.merged(t, "owner/repo", "Errors need context.", true)
	pass, input := w.run(t, false)
	if len(input.Evidence) != 1 || len(input.Lessons) != 1 {
		t.Fatalf("the second pass read the first's evidence again: %+v", input)
	}
	proposed := w.lessons(t, lessons.Proposed)
	if len(proposed) != 1 || proposed[0].ProposedIn != pass.ID || proposed[0].Jobs() != 3 || proposed[0].Scope != "owner/repo" {
		t.Fatalf("proposed = %+v", proposed)
	}
	if got := state(t, w.e, pass.ID); got != jobs.PRReady {
		t.Fatalf("the pass is %s; its pull request waits for a person", got)
	}
	if merges := fakeForge(w.e).Comments(); len(merges) != 0 {
		t.Fatalf("the pass commented %+v", merges)
	}
}

// A comment PR Steward acted on is in the job's log too, and is read from the
// forge as it is, so the log's copy is no second correction.
func TestAPullRequestCommentInTheJobsLogIsNoReply(t *testing.T) {
	e, _, job := jobWithOpenPR(t)
	at := time.Now().UTC()
	note := jobs.Note{By: "alice", Comment: jobs.Comment{Body: "Wrap errors.", Key: jobs.PRCommentKey("github.com", "diff-1")}}
	if _, ok, err := e.Store.ActOnPRComments(t.Context(), jobOf(t, e, job.ID), jobs.PRComments{Through: at, Act: jobs.PRFix, By: "alice", Notes: []jobs.Note{note}}); err != nil || !ok {
		t.Fatalf("ActOnPRComments = %v, %v", ok, err)
	}
	merged := at.Add(2 * time.Hour)
	corrections := func() int {
		found, err := e.correctionsFrom(t.Context(), jobstore.Facts{ID: job.ID, MergedAt: &merged}, "", nil, []forge.Commit{{SHA: "c", Bot: true, At: at.Add(time.Hour)}}, func(string) bool { return true })
		if err != nil {
			t.Fatal(err)
		}
		return len(found)
	}
	if got := corrections(); got != 0 {
		t.Fatalf("%d corrections from the log's copy of a comment, want none", got)
	}
	if _, err := e.Store.Reply(t.Context(), job.ID, "alice", "", []jobs.Comment{{Body: "And log them."}}); err != nil {
		t.Fatal(err)
	}
	if got := corrections(); got != 1 {
		t.Fatalf("%d corrections from a reply, want 1", got)
	}
}

func TestALessonTheFactoryStatesIsNotProposed(t *testing.T) {
	w := newLessonsWorld(t)
	for range 3 {
		w.merged(t, "owner/repo", "Run gofmt.", true)
	}
	w.run(t, true)
	if proposed := w.lessons(t, lessons.Proposed); len(proposed) != 0 {
		t.Fatalf("a stated lesson was proposed: %+v", proposed)
	}
}

func TestALessonWhosePullRequestClosedIsNotProposedAgain(t *testing.T) {
	w := newLessonsWorld(t)
	for range 3 {
		w.merged(t, "owner/repo", "Wrap the error.", true)
	}
	pass, _ := w.run(t, false)
	w.fake.SetPR("owner/factory", pass.Branch(), &forge.PR{Number: 1001, Closed: true, ChangedAt: time.Now()})
	advance(t, w.e, pass.ID)
	if got := jobOf(t, w.e, pass.ID); got.PRState != jobs.PRClosed {
		t.Fatalf("the pass's pull request is %q", got.PRState)
	}
	w.merged(t, "owner/repo", "Wrap the error, again.", true)
	_, input := w.run(t, false)
	if len(input.Lessons) != 1 || input.Lessons[0].State != lessons.Rejected {
		t.Fatalf("the closed lesson did not come back rejected: %+v", input.Lessons)
	}
	if proposed := w.lessons(t, lessons.Proposed); len(proposed) != 0 {
		t.Fatalf("a rejected lesson with 4 of the 6 jobs it needs was proposed: %+v", proposed)
	}
}

func TestOneCorrectionAcrossTwoProjectsIsASharedLesson(t *testing.T) {
	w := newLessonsWorld(t)
	w.merged(t, "owner/repo", "Wrap the error.", true)
	w.merged(t, "owner/api", "Wrap the error.", true)
	w.merged(t, "owner/repo", "Wrap the error.", true)
	w.run(t, false)
	proposed := w.lessons(t, lessons.Proposed)
	if len(proposed) != 1 || proposed[0].Scope != "" || proposed[0].Root() != "factory/" {
		t.Fatalf("proposed = %+v", proposed)
	}
}
