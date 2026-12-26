package runner

import (
	"reflect"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

func startAt(t *testing.T, repository, commit string, behind int) *runnerv1.WorkStart {
	t.Helper()
	return &runnerv1.WorkStart{BaseBranch: "main", SHA: runTestGit(t, repository, "rev-parse", commit), Behind: behind}
}

func checkStart(t *testing.T, got, want *runnerv1.WorkStart) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the work starts at %+v, want %+v", got, want)
	}
}

func TestAGateShowsWhereTheWorkStarts(t *testing.T) {
	const (
		shallow   = `git clone --quiet --depth=3 "file://$REMOTE" . && git switch --quiet -c "$TSUNE_BRANCH"`
		longMerge = "git add -A && git commit -qm First && git switch -q -c side && for n in 1 2 3; do echo $n > side.txt && git add . && git commit -qm $n || exit 1; done && git switch -q main && git merge -q --no-ff -m Merge side && echo x > x"
	)
	older := func(commit string, behind int) func(*testing.T, string) *runnerv1.WorkStart {
		return func(t *testing.T, bare string) *runnerv1.WorkStart { return startAt(t, bare, commit, behind) }
	}
	for name, test := range map[string]struct {
		gateRepository
		want func(*testing.T, string) *runnerv1.WorkStart
	}{
		"an older main":                          {gateRepository{base: twoCommitsOnMain, work: "git reset -q --hard origin/main~1\n"}, older("main~1", 1)},
		"commits on an old main":                 {gateRepository{base: twoCommitsOnMain, work: "git reset -q --hard origin/main~1\necho x > x\n" + commitAll}, older("main~1", 1)},
		"an older main in a shallow clone":       {gateRepository{checkout: shallow, base: longMerge, work: "git reset -q --hard origin/main~2\n"}, older("main~2", 0)},
		"an older main that a shallow clone has": {gateRepository{checkout: shallow, base: longMerge, work: "git reset -q --hard origin/main~1\n"}, older("main~1", 1)},
		"an older main and merges":               {gateRepository{base: longMerge, work: "git reset -q --hard origin/main~2\n"}, older("main~2", 5)},
		"a history of its own": {gateRepository{base: twoCommitsOnMain, work: "git switch -q --orphan pages\necho page > index.html\n" + commitAll}, func(*testing.T, string) *runnerv1.WorkStart {
			return &runnerv1.WorkStart{BaseBranch: "main"}
		}},
		"the tip of main":          {gateRepository{base: twoCommitsOnMain, work: "echo x > x\n" + commitAll}, nil},
		"nothing changed":          {gateRepository{base: twoCommitsOnMain, work: "true\n"}, nil},
		"a merge that has the tip": {gateRepository{base: twoCommitsOnMain, work: "git reset -q --hard origin/main~1\necho x > x\n" + commitAll + "git merge -q -s ours -m Merge origin/main\n"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bare := seedRemote(t, "", test.base)
			job, clean := gatedJob{}, t.TempDir()
			runTestGit(t, clean, "clone", "--quiet", bare, ".")
			job.base = asTheGateShows(filesIn(t, clean))
			job.first, job.made = run(t, stepsRequest(test.steps(bare, test.work)...))
			job.second, job.given = run(t, resumeAt(test.steps(bare, "exit 99"), job.first.Checkpoint))
			job.mustGoOn(t)
			checkSameFiles(t, "the next step", filesIn(t, job.given.Directory), filesIn(t, job.made.Directory))
			var want *runnerv1.WorkStart
			if test.want != nil {
				want = test.want(t, bare)
			}
			checkStart(t, job.first.Checkpoint.Start, want)
		})
	}
}

func TestALaterGateComparesTheWorkWithTheMainOfItsOwnRun(t *testing.T) {
	for name, test := range map[string]struct {
		checkout string
		behind   int
	}{
		"a whole clone":   {"", 1},
		"a shallow clone": {`git clone --quiet --depth=1 "file://$REMOTE" . && git switch --quiet -c "$TSUNE_BRANCH"`, 0},
	} {
		t.Run(name, func(t *testing.T) { laterGate(t, test.checkout, test.behind) })
	}
}

func laterGate(t *testing.T, checkout string, behind int) {
	t.Helper()
	bare := seedRemote(t, "", "")
	steps := gateRepository{checkout: checkout}.steps(bare, "echo x > x\n"+commitAll)
	steps = append(steps, runnerv1.Step{Name: "again", Gate: &runnerv1.Gate{Message: "Go on?"}}, runnerv1.Step{Name: "last", Run: "true"})
	first, _ := run(t, stepsRequest(steps...))
	if first.State != StateWaiting {
		t.Fatalf("the run to the first gate = %s %q", first.State, first.Error)
	}
	checkStart(t, first.Checkpoint.Start, nil)
	want := startAt(t, bare, "main", behind)
	runTestShell(t, t.TempDir(), "git clone -q '"+bare+"' . && echo n > n.txt && git add . && git commit -qm Newer && git push -q origin main")
	second, _ := run(t, resumeAt(steps, first.Checkpoint))
	if second.State != StateWaiting {
		t.Fatalf("the run to the second gate = %s %q", second.State, second.Error)
	}
	checkStart(t, second.Checkpoint.Start, want)
}
