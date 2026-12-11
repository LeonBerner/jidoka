package lessons

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

// evidence is a person's comment on job, in repo, a day before now.
func evidence(id, job, repo string) Evidence {
	return Evidence{ID: id, JobID: job, Repo: repo, Kind: Comment, At: now.Add(-24 * time.Hour), Quote: "Wrap the error."}
}

func input(lessons []Lesson, found ...Evidence) Input {
	return Input{Config: Defaults, MergedJobs: Defaults.MinMergedJobs, Evidence: found, Lessons: lessons}
}

// carried is the lessons a store keeps after plan: the ones a pass may read
// again.
func carried(plan PassPlan) []Lesson {
	var kept []Lesson
	for _, lesson := range plan.Lessons {
		if lesson.State == Candidate || lesson.State == Rejected {
			kept = append(kept, lesson)
		}
	}
	return kept
}

func TestThreeJobsAcrossTwoPassesMakeOneLessonAndTwoMakeNone(t *testing.T) {
	first := Plan(input(nil, evidence("e1", "j_1", "owner/app"), evidence("e2", "j_2", "owner/app")),
		[]Group{{Statement: "Wrap errors with context.", Change: Rule, Evidence: []string{"e1", "e2"}}}, "j_pass1", now)
	if len(first.Proposed) != 0 || len(first.Lessons) != 1 || first.Lessons[0].State != Candidate {
		t.Fatalf("two jobs: %+v", first)
	}
	lesson := first.Lessons[0]
	second := Plan(input(carried(first), evidence("e3", "j_3", "owner/app")),
		[]Group{{Lesson: lesson.ID, Statement: "Wrap errors with context.", Change: Rule, Evidence: []string{"e3"}}}, "j_pass2", now)
	if !slices.Equal(second.Proposed, []string{lesson.ID}) {
		t.Fatalf("three jobs proposed %q, want %q", second.Proposed, lesson.ID)
	}
	proposed, _ := second.Lesson(lesson.ID)
	if proposed.State != Proposed || proposed.ProposedIn != "j_pass2" || proposed.ProposedJobs != 3 || len(proposed.Evidence) != 3 {
		t.Fatalf("proposed lesson = %+v", proposed)
	}
}

func TestALessonTheFactoryStatesIsNotProposed(t *testing.T) {
	plan := Plan(input(nil, evidence("e1", "j_1", "o/a"), evidence("e2", "j_2", "o/a"), evidence("e3", "j_3", "o/a")),
		[]Group{{Statement: "Run gofmt.", Evidence: []string{"e1", "e2", "e3"}, Stated: true}}, "j_pass", now)
	if len(plan.Proposed) != 0 || len(plan.Lessons) != 1 || plan.Lessons[0].State != Candidate {
		t.Fatalf("plan = %+v", plan)
	}
	sharper := Plan(input(carried(plan)), []Group{{Lesson: plan.Lessons[0].ID, Statement: "Run gofmt before every commit.", Change: Sharpen}}, "j_pass2", now)
	if len(sharper.Proposed) != 1 || sharper.Lessons[0].Change != Sharpen {
		t.Fatalf("a sharper wording was not proposed: %+v", sharper)
	}
}

func TestARejectedLessonWaitsUntilItsJobsDouble(t *testing.T) {
	rejected := Lesson{ID: "ls_r", Statement: "Prefer tables.", Change: Rule, State: Rejected, ProposedJobs: 3, ProposedIn: "j_old",
		Evidence: []Evidence{evidence("e1", "j_1", "o/a"), evidence("e2", "j_2", "o/a"), evidence("e3", "j_3", "o/a")}}
	grow := func(jobs ...int) PassPlan {
		var found []Evidence
		var ids []string
		for _, job := range jobs {
			id := fmt.Sprintf("n%d", job)
			found, ids = append(found, evidence(id, fmt.Sprintf("j_%d", job), "o/a")), append(ids, id)
		}
		return Plan(input([]Lesson{rejected}, found...), []Group{{Lesson: "ls_r", Statement: "Prefer tables.", Evidence: ids}}, "j_pass", now)
	}
	if plan := grow(4, 5); len(plan.Proposed) != 0 {
		t.Fatalf("five jobs proposed it again: %+v", plan.Proposed)
	}
	if plan := grow(4, 5, 6); !slices.Equal(plan.Proposed, []string{"ls_r"}) {
		t.Fatalf("six jobs proposed %q", plan.Proposed)
	}
}

func TestRunsThatStruggledNeverMakeALessonQualifyAlone(t *testing.T) {
	var found []Evidence
	for job := 1; job <= 4; job++ {
		struggle := evidence(fmt.Sprintf("e%d", job), fmt.Sprintf("j_%d", job), "o/a")
		struggle.Kind = Struggle
		found = append(found, struggle)
	}
	plan := Plan(input(nil, found...), []Group{{Statement: "Tests are slow.", Evidence: []string{"e1", "e2", "e3", "e4"}}}, "j_pass", now)
	if len(plan.Proposed) != 0 {
		t.Fatalf("struggles alone proposed %q", plan.Proposed)
	}
}

func TestALessonFromOneProjectIsThatProjectsAndFromTwoIsShared(t *testing.T) {
	plan := Plan(input(nil,
		evidence("a1", "j_1", "owner/app"), evidence("a2", "j_2", "owner/app"), evidence("a3", "j_3", "owner/app"),
		evidence("b1", "j_4", "owner/app"), evidence("b2", "j_5", "git.example.com/team/api"), evidence("b3", "j_6", "owner/app"),
	), []Group{
		{Statement: "Use the app's logger.", Evidence: []string{"a1", "a2", "a3"}},
		{Statement: "Wrap errors with context.", Evidence: []string{"b1", "b2", "b3"}},
	}, "j_pass", now)
	roots := map[string]string{}
	for _, lesson := range plan.Lessons {
		roots[lesson.Statement] = lesson.Scope + " " + lesson.Root()
	}
	want := map[string]string{
		"Use the app's logger.":     "owner/app factory/projects/owner/app/",
		"Wrap errors with context.": " factory/",
	}
	if len(plan.Proposed) != 2 || fmt.Sprint(roots) != fmt.Sprint(want) {
		t.Fatalf("roots = %q, proposed %q", roots, plan.Proposed)
	}
}

func TestPlanBelievesAGroupOnlyAsFarAsTheInputBearsItOut(t *testing.T) {
	held := Lesson{ID: "ls_h", Statement: "Keep functions short.", State: Candidate, LastEvidenceAt: now, Evidence: []Evidence{evidence("h1", "j_9", "o/a")}}
	plan := Plan(input([]Lesson{held}, evidence("e1", "j_1", "o/a"), evidence("e2", "j_2", "o/a")), []Group{
		{Statement: "Invented.", Evidence: []string{"made-up", "also-made-up"}},
		{Statement: "First claim.", Evidence: []string{"e1", "h1"}},
		{Statement: "Second claim.", Evidence: []string{"e1", "e2"}},
		{Lesson: "ls_unknown", Statement: "", Evidence: []string{"nothing"}},
	}, "j_pass", now)
	byStatement := map[string][]string{}
	for _, lesson := range plan.Lessons {
		for _, each := range lesson.Evidence {
			byStatement[lesson.Statement] = append(byStatement[lesson.Statement], each.ID)
		}
	}
	want := map[string][]string{"First claim.": {"e1"}, "Second claim.": {"e2"}}
	if fmt.Sprint(byStatement) != fmt.Sprint(want) {
		t.Fatalf("lessons = %v, want %v", byStatement, want)
	}
}

func TestAPassProposesAtMostItsShareMostJobsFirst(t *testing.T) {
	var found []Evidence
	var groups []Group
	for lesson := 0; lesson < 7; lesson++ {
		group := Group{Statement: fmt.Sprintf("Lesson %d.", lesson)}
		for job := 0; job < 3+lesson; job++ {
			id := fmt.Sprintf("e%d-%d", lesson, job)
			found = append(found, evidence(id, fmt.Sprintf("j_%d_%d", lesson, job), "o/a"))
			group.Evidence = append(group.Evidence, id)
		}
		groups = append(groups, group)
	}
	plan := Plan(input(nil, found...), groups, "j_pass", now)
	var statements []string
	for _, id := range plan.Proposed {
		lesson, _ := plan.Lesson(id)
		statements = append(statements, lesson.Statement)
	}
	if want := []string{"Lesson 6.", "Lesson 5.", "Lesson 4.", "Lesson 3.", "Lesson 2."}; !slices.Equal(statements, want) {
		t.Fatalf("proposed %q, want %q", statements, want)
	}
}

func TestNoPassProposesBeforeEnoughJobsMerged(t *testing.T) {
	early := input(nil, evidence("e1", "j_1", "o/a"), evidence("e2", "j_2", "o/a"), evidence("e3", "j_3", "o/a"))
	early.MergedJobs = Defaults.MinMergedJobs - 1
	plan := Plan(early, []Group{{Statement: "Wrap errors.", Evidence: []string{"e1", "e2", "e3"}}, {Statement: "Drop rule 4.", Change: Remove}}, "j_pass", now)
	if len(plan.Proposed) != 0 || len(plan.Removals) != 0 || len(plan.Lessons) != 1 {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestACandidateThatWentQuietExpires(t *testing.T) {
	quiet := Lesson{ID: "ls_q", Statement: "Old.", State: Candidate, LastEvidenceAt: now.Add(-Defaults.Quiet() - time.Hour), Evidence: []Evidence{evidence("q1", "j_1", "o/a")}}
	fresh := Lesson{ID: "ls_f", Statement: "New.", State: Candidate, LastEvidenceAt: now.Add(-time.Hour), Evidence: []Evidence{evidence("f1", "j_2", "o/a")}}
	plan := Plan(input([]Lesson{quiet, fresh}), nil, "j_pass", now)
	if len(plan.Lessons) != 1 || plan.Lessons[0].ID != "ls_q" || plan.Lessons[0].State != Expired {
		t.Fatalf("plan = %+v", plan.Lessons)
	}
}

func TestAStatementIsOneCappedLine(t *testing.T) {
	long := "Line one\n\n## Heading   " + fmt.Sprintf("%0400d", 0)
	plan := Plan(input(nil, evidence("e1", "j_1", "o/a")), []Group{{Statement: long, Evidence: []string{"e1"}}}, "j_pass", now)
	text := plan.Lessons[0].Statement
	if len([]rune(text)) != maxStatement+1 || text[:22] != "Line one ## Heading 00" {
		t.Fatalf("statement = %q", text)
	}
}

func TestAProposedLessonSettlesByItsPullRequest(t *testing.T) {
	proposed := Lesson{State: Proposed}
	for outcome, want := range map[Outcome]State{Open: Proposed, Landed: Merged, Closed: Rejected, Lost: Candidate} {
		if got := Settle(proposed, outcome); got != want {
			t.Errorf("%s: %s, want %s", outcome, got, want)
		}
	}
	if got := Settle(Lesson{State: Merged}, Closed); got != Merged {
		t.Errorf("a merged lesson moved to %s", got)
	}
}
