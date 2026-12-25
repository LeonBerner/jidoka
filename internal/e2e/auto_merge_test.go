package e2e

import (
	"net/http"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

func TestANewProjectIsInObserveModeUntilItsAutoMergeIsTurnedOn(t *testing.T) {
	s := startWith(t, options{claude: claudeScript, repositories: "[]", projects: "projects: {}\n"})
	setup := jidokav1connect.NewSetupServiceClient(http.DefaultClient, "http://"+s.address+"/api")
	if _, err := setup.AddProject(t.Context(), withToken(connect.NewRequest(&jidokav1.AddProjectRequest{Repository: "owner/repo"}), s.token)); err != nil {
		t.Fatal(err)
	}
	observed := s.createPromptJob(t, "api:observed", "default", "Add a thing")
	s.waitForState(t, observed.Id, jobs.PRReady)
	labelled := func(name string) bool {
		return slices.ContainsFunc(s.github.RepoLabels(), func(label fakegh.Label) bool { return label.Name == name })
	}
	if merged := s.github.Merged(); len(merged) != 0 || !labelled("merge-gate:observe") {
		t.Fatalf("merged = %v, labels = %+v, want the pull request left open with merge-gate:observe", merged, s.github.RepoLabels())
	}

	on := connect.NewRequest(&jidokav1.UpdateProjectRequest{
		Project:    &jidokav1.Project{Repository: "owner/repo", AutoMerge: true},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"auto_merge"}},
	})
	if _, err := setup.UpdateProject(t.Context(), withToken(on, s.token)); err != nil {
		t.Fatal(err)
	}
	merging := s.createPromptJob(t, "api:merging", "default", "Add another thing")
	s.waitForState(t, merging.Id, jobs.Done)
	if merged := s.github.Merged(); len(merged) != 1 || !labelled("merge-gate:auto-merge") {
		t.Fatalf("merged = %v, labels = %+v, want the second job's pull request alone merged", merged, s.github.RepoLabels())
	}
}
