package controlplane

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func (f *fixture) setProjectAutoMerge(t *testing.T, token, repository string, on bool) (*jidokav1.Setup, error) {
	t.Helper()
	request := &jidokav1.SetProjectAutoMergeRequest{Repository: repository, AutoMerge: on}
	response, err := f.setupClient().SetProjectAutoMerge(t.Context(), withToken(connect.NewRequest(request), token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Setup, nil
}

// autoMergingIn lists the projects in setup that auto-merge, in its order.
func autoMergingIn(setup *jidokav1.Setup) []string {
	var on []string
	for _, project := range setup.Projects {
		if project.AutoMerge {
			on = append(on, project.Repository)
		}
	}
	return on
}

func TestAProjectsAutoMergeComesFromTheFileThatListsItOrFromSettings(t *testing.T) {
	f := newFixture(t)
	f.listing([]string{"owner/repo", "owner/listed"}, map[string]config.Project{"owner/repo": {AutoMerge: true}})
	for _, repository := range []string{"Owner/Listed", "owner/app", "owner/new"} {
		if err := f.server.factoryStore.AddProject(t.Context(), repository, "alice"); err != nil {
			t.Fatal(err)
		}
	}
	for _, repository := range []string{"Owner/Listed", "owner/app"} {
		if _, err := f.server.factoryStore.SetProjectAutoMerge(t.Context(), repository, true); err != nil {
			t.Fatal(err)
		}
	}
	for repository, want := range map[string]bool{
		"Owner/Repo": true, "owner/listed": false, "Owner/App": true, "owner/new": false, "owner/gone": false,
	} {
		if got, err := f.server.projectAutoMerge(t.Context(), repository); err != nil || got != want {
			t.Errorf("%s auto-merges = %t, err = %v, want %t", repository, got, err, want)
		}
	}
}

func TestSettingsTurnsAutoMergeOnForAProjectAddedInTheApp(t *testing.T) {
	f := newFixture(t)
	f.listing([]string{"owner/repo"}, map[string]config.Project{"owner/repo": {AutoMerge: true}})
	setup, err := f.addProject(t, "owner/app")
	if err != nil {
		t.Fatal(err)
	}
	if on := autoMergingIn(setup); !slices.Equal(on, []string{"owner/repo"}) {
		t.Fatalf("projects that auto-merge = %v, want a new project in observe mode", on)
	}
	if setup, err = f.setProjectAutoMerge(t, f.token, "Owner/App", true); err != nil {
		t.Fatal(err)
	}
	if on := autoMergingIn(setup); !slices.Equal(on, []string{"owner/repo", "owner/app"}) {
		t.Fatalf("projects that auto-merge = %v, want both", on)
	}
	if setup, err = f.setProjectAutoMerge(t, f.token, "owner/app", false); err != nil || slices.Contains(autoMergingIn(setup), "owner/app") {
		t.Fatalf("setup = %v, err = %v, want owner/app back in observe mode", setup, err)
	}

	for _, refused := range []struct {
		name, token, repository string
		code                    connect.Code
		want                    string
	}{
		{"a project config.yaml lists", f.token, "owner/repo", connect.CodeFailedPrecondition, "set auto_merge under projects there"},
		{"no such project", f.token, "owner/unknown", connect.CodeNotFound, "not a project"},
		{"someone who is no admin", f.newScopedToken(t, "runs-only", identity.ScopeRun), "owner/app", connect.CodePermissionDenied, ""},
	} {
		if _, err := f.setProjectAutoMerge(t, refused.token, refused.repository, true); codeOf(err) != refused.code || !strings.Contains(err.Error(), refused.want) {
			t.Errorf("%s: err = %v, want %s with %q", refused.name, err, refused.code, refused.want)
		}
	}
}
