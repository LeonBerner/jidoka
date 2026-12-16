package factory

import (
	"reflect"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/ship"
)

func TestAPipelineSaysWhatItsPushGuardHolds(t *testing.T) {
	files := validFactory()
	files["pipelines/default.yaml"] = defaultPipeline + `push_guard:
  protect: ["deploy/**"]
  allow: ["deploy/README.md"]
  max_files: 7
  max_bytes: 4096
  scanner: gitleaks stdin
`
	files["pipelines/child.yaml"] = "extends: default\npush_guard:\n  allow: [\"deploy/docs/**\"]\n  max_files: 9\n"
	files["pipelines/open.yaml"] = "extends: default\npush_guard:\n  protect: []\n  scanner: \"\"\n"
	files["pipelines/quiet.yaml"] = "description: Quiet.\nsteps:\n  - name: only\n    run: \"true\"\n"
	loaded, err := Load(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]runnerv1.PushGuard{
		"default": {Protect: []string{"deploy/**"}, Allow: []string{"deploy/README.md"}, MaxFiles: 7, MaxBytes: 4096, Scanner: "gitleaks stdin"},
		"child":   {Protect: []string{"deploy/**"}, Allow: []string{"deploy/docs/**"}, MaxFiles: 9, MaxBytes: 4096, Scanner: "gitleaks stdin"},
		"open":    {Protect: []string{}, Allow: []string{"deploy/README.md"}, MaxFiles: 7, MaxBytes: 4096},
		"quiet":   ship.DefaultPushGuard(),
	} {
		if got := loaded.Pipelines[name].PushGuard.Policy(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: push guard = %+v, want %+v", name, got, want)
		}
	}

	// A job keeps its factory as sources, so its guard is the one it started with.
	snapshot, err := FromSources(loaded.Sources)
	if err != nil {
		t.Fatal(err)
	}
	if !snapshot.Pipelines["child"].Equal(loaded.Pipelines["child"]) || snapshot.Pipelines["child"].PushGuard.Policy().MaxFiles != 9 {
		t.Errorf("the snapshot's push guard = %+v", snapshot.Pipelines["child"].PushGuard)
	}
}
