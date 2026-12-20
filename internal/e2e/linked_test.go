package e2e

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// A job in the home plans a change, and its trigger step starts one linked job
// in each of two projects, as the plan's file lists them.
func TestAJobInTheHomeStartsLinkedJobsInTwoProjects(t *testing.T) {
	s := startWith(t, options{
		repositories: "[acme/home, acme/storefront, acme/payments-api]",
		projects:     "projects:\n  acme/home: {}\n  acme/storefront:\n    home: acme/home\n  acme/payments-api:\n    home: acme/home\n",
		factory: func(t *testing.T, directory string) {
			writeFile(t, filepath.Join(directory, "pipelines/plan.yaml"), `description: Plan a change across the home's projects.
steps:
  - name: plan
    run: |
      cat > "$JIDOKA_DIR/jobs.json" <<'EOF'
      [{"repo": "acme/storefront", "title": "Show the currency", "prompt": "Show the currency next to each price."},
       {"repo": "acme/payments-api", "title": "Return the currency", "prompt": "Add currency to GET /prices."}]
      EOF
  - name: start-work
    trigger:
      from: jobs.json
      pipelines: [note]
      max: 2
`, 0o600)
			writeFile(t, filepath.Join(directory, "pipelines/note.yaml"), `description: Say which repository the job is in.
steps:
  - name: note
    run: echo "changed $JIDOKA_REPO" > "$JIDOKA_DIR/result.md"
`, 0o600)
		},
	})
	parent, created, err := s.store.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "api", Repo: "acme/home", Title: "Add a currency field everywhere", Body: "Add a currency field everywhere.", Agent: "plan", CreatedBy: "alice", SourceKey: "api:plan"})
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	s.waitForState(t, parent.ID, jobs.Done)

	var children []jobstore.Job
	eventually(t, "start both linked jobs", func() bool {
		children, err = s.store.ChildJobs(t.Context(), parent.ID)
		return err == nil && len(children) == 2
	})
	slices.SortFunc(children, func(a, b jobstore.Job) int { return strings.Compare(a.Repo, b.Repo) })
	want := []struct{ repo, title string }{{"acme/payments-api", "Return the currency"}, {"acme/storefront", "Show the currency"}}
	for index, child := range children {
		if child.Repo != want[index].repo || child.Title != want[index].title || child.Agent != "note" {
			t.Fatalf("child %d = %s %q in %s, want %+v", index, child.Agent, child.Title, child.Repo, want[index])
		}
		s.waitForState(t, child.ID, jobs.Done)
		runs, err := s.runs.ForJob(t.Context(), child.ID)
		if err != nil || len(runs) != 1 || runs[0].Report == nil || runs[0].Report.Summary != "changed "+child.Repo {
			t.Fatalf("runs of %s = %+v, err = %v", child.Repo, runs, err)
		}
	}
}

// Work from an issue in the home: the plan starts a job in each of two
// projects, each knows the issue it is part of, and the last of their pull
// requests to merge comments on the issue once, which stays open.
func TestWorkFromAnIssueInTheHomeEndsWithOneCommentOnIt(t *testing.T) {
	gates := t.TempDir()
	s := startWith(t, options{
		// Both parts run at once: each waits for the test to give it a pull request.
		slots:        2,
		repositories: "[acme/home, acme/storefront, acme/payments-api]",
		projects:     "projects:\n  acme/home: {}\n  acme/storefront:\n    home: acme/home\n  acme/payments-api:\n    home: acme/home\n",
		factory: func(t *testing.T, directory string) {
			writeFile(t, filepath.Join(directory, "pipelines/plan.yaml"), `description: Plan a change across the home's projects.
steps:
  - name: plan
    run: |
      cat > "$JIDOKA_DIR/jobs.json" <<'EOF'
      [{"repo": "acme/storefront", "title": "Show the currency", "prompt": "Show the currency next to each price."},
       {"repo": "acme/payments-api", "title": "Return the currency", "prompt": "Add currency to GET /prices."}]
      EOF
  - name: start-work
    trigger:
      from: jobs.json
      pipelines: [part]
      max: 2
`, 0o600)
			// A part waits until the test has given its branch a pull request.
			writeFile(t, filepath.Join(directory, "pipelines/part.yaml"), `description: Do one part of the work.
steps:
  - name: part
    run: |
      until [ -f "`+gates+`/$JIDOKA_JOB_ID" ]; do sleep 0.1; done
      echo "part of $JIDOKA_PART_OF, issue '$JIDOKA_ISSUE'" > "$JIDOKA_DIR/result.md"
`, 0o600)
		},
	})
	s.github.SetIssue(12, "Add a currency field everywhere", "Prices need a currency.")
	parent, created, err := s.store.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "api", Repo: "acme/home", IssueNumber: 12, Title: "Add a currency field everywhere", Body: "Work on issue #12.", Agent: "plan", CreatedBy: "alice", SourceKey: "api:plan-issue"})
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	s.waitForState(t, parent.ID, jobs.Done)
	var children []jobstore.Job
	eventually(t, "start both linked jobs", func() bool {
		children, err = s.store.ChildJobs(t.Context(), parent.ID)
		return err == nil && len(children) == 2
	})
	slices.SortFunc(children, func(a, b jobstore.Job) int { return strings.Compare(a.Repo, b.Repo) })

	done := func() []string {
		var found []string
		for _, post := range s.github.Posted() {
			if post.Number == 12 && strings.Contains(post.Body, "of this work") {
				found = append(found, post.Body)
			}
		}
		return found
	}
	for index, child := range children {
		number := 40 + index
		s.github.SetBranchPR(child.Branch(), number, "MERGED", false)
		writeFile(t, filepath.Join(gates, child.ID), "", 0o600)
		merged := s.waitForState(t, child.ID, jobs.Done)
		if merged.MergedAt == nil {
			t.Fatalf("%s = %+v, want its pull request merged", child.Repo, merged)
		}
		runs, err := s.runs.ForJob(t.Context(), child.ID)
		if err != nil || len(runs) != 1 || runs[0].Report == nil || runs[0].Report.Summary != "part of acme/home#12, issue ''" {
			t.Fatalf("runs of %s = %+v, err = %v; want it to know the issue it is part of, and close none", child.Repo, runs, err)
		}
		if index == 0 {
			if comments := done(); len(comments) != 0 {
				t.Fatalf("one of two merged, and the issue heard %q", comments)
			}
		}
	}
	eventually(t, "one comment on the issue once the last part merged", func() bool { return len(done()) == 1 })
	body := done()[0]
	for _, want := range []string{"All 2 pull requests of this work have merged", "acme/payments-api#40", "acme/storefront#41", "close it when nothing is missing"} {
		if !strings.Contains(body, want) {
			t.Fatalf("comment lacks %q:\n%s", want, body)
		}
	}
	if slices.Contains(s.github.Closed(), "12") {
		t.Fatal("Jidoka closed the issue")
	}
}

// Work that does not split cleanly: the storefront needs the API's change. The
// plan starts the storefront when the API's pull request opens, and the
// storefront's run clones the API job's branch, the work that is not merged yet,
// and runs its check against it. A branch no job of the work owns is refused.
func TestALinkedJobRunsItsChecksAgainstASiblingsOpenPullRequest(t *testing.T) {
	gates := t.TempDir()
	payments := newRemote(t)
	s := startWith(t, options{
		repositories: "[acme/home, acme/storefront, acme/payments-api]",
		projects:     "projects:\n  acme/home: {}\n  acme/storefront:\n    home: acme/home\n  acme/payments-api:\n    home: acme/home\n",
		factory: func(t *testing.T, directory string) {
			writeFile(t, filepath.Join(directory, "pipelines/plan.yaml"), `description: Plan a change across the home's projects.
steps:
  - name: plan
    run: |
      cat > "$JIDOKA_DIR/jobs.json" <<'EOF'
      [{"repo": "acme/payments-api", "title": "Return the currency", "prompt": "Add currency to GET /prices.", "pipeline": "api",
        "on_pr": [{"repo": "acme/storefront", "title": "Show the currency", "prompt": "Show the currency the API returns.", "pipeline": "storefront"}]}]
      EOF
  - name: start-work
    trigger:
      from: jobs.json
      pipelines: [api, storefront]
      max: 2
`, 0o600)
			// The API job pushes its change, then waits until the test has
			// given its branch a pull request.
			writeFile(t, filepath.Join(directory, "pipelines/api.yaml"), `description: Return the currency.
steps:
  - name: change
    run: |
      git clone --quiet "`+payments+`" work && cd work
      echo usd > currency.txt && git add currency.txt
      git -c user.name=A -c user.email=a@example.test commit --quiet -m "Return the currency"
      git push --quiet origin "HEAD:refs/heads/$JIDOKA_BRANCH"
      until [ -f "`+gates+`/$JIDOKA_JOB_ID" ]; do sleep 0.1; done
`, 0o600)
			writeFile(t, filepath.Join(directory, "pipelines/storefront.yaml"), `description: Show the currency, checked against the API's branch.
steps:
  - name: check
    run: |
      n=${GIT_CONFIG_COUNT:-0}
      export "GIT_CONFIG_KEY_$n=url.`+payments+`.insteadOf" "GIT_CONFIG_VALUE_$n=https://github.com/acme/payments-api.git" "GIT_CONFIG_COUNT=$((n+1))"
      branch=$(printf '%s' "$JIDOKA_SIBLINGS" | grep -o '"branch":"[^"]*"' | cut -d'"' -f4)
      if jidoka checkout --read acme/payments-api --branch main; then echo "cloned main"; exit 1; fi
      out=$(jidoka checkout --read acme/payments-api --branch "$branch")
      directory=$(echo "$out" | sed -n 1p)
      grep -qx usd "$directory/currency.txt"
      echo "checked against $branch at $(echo "$out" | sed -n 2p)" > "$JIDOKA_DIR/result.md"
`, 0o600)
		},
	})
	parent, created, err := s.store.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "api", Repo: "acme/home", Title: "Add a currency field everywhere", Body: "Add a currency field everywhere.", Agent: "plan", CreatedBy: "alice", SourceKey: "api:plan-together"})
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	s.waitForState(t, parent.ID, jobs.Done)
	var api jobstore.Job
	eventually(t, "start the API job", func() bool {
		children, err := s.store.ChildJobs(t.Context(), parent.ID)
		if err == nil && len(children) == 1 {
			api = children[0]
		}
		return api.ID != ""
	})
	eventually(t, "push the API's branch", func() bool {
		_, err := exec.Command("git", "-C", payments, "rev-parse", "--verify", "--quiet", "refs/heads/"+api.Branch()).Output()
		return err == nil
	})
	s.github.SetBranchPR(api.Branch(), 40, "OPEN", false)
	writeFile(t, filepath.Join(gates, api.ID), "", 0o600)

	var storefront jobstore.Job
	eventually(t, "start the storefront when the API's pull request opens", func() bool {
		children, err := s.store.ChildJobs(t.Context(), api.ID)
		if err == nil && len(children) == 1 {
			storefront = children[0]
		}
		return storefront.ID != ""
	})
	s.waitForState(t, storefront.ID, jobs.Done)
	runs, err := s.runs.ForJob(t.Context(), storefront.ID)
	tip := git(t, payments, "rev-parse", api.Branch())
	if want := "checked against " + api.Branch() + " at " + tip; err != nil || len(runs) != 1 || runs[0].Report == nil || runs[0].Report.Summary != want {
		t.Fatalf("runs of the storefront = %+v, err = %v; want %q", runs, err, want)
	}
}
