package e2e

import (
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
