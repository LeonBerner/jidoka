package factory

import (
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"
)

func TestFromSourcesRebuildsWhatLoadRead(t *testing.T) {
	files := validFactory()
	files["agents/review.md"] = "---\nharness: codex\n---\nReview the branch.\n"
	files["pipelines/review.yaml"] = "description: Review.\nsteps:\n  - name: review\n    agent: review\n"
	loaded, err := loadAlone(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(loaded.Sources, files) {
		t.Fatalf("sources = %v", loaded.Sources)
	}
	rebuilt, err := FromSources(loaded.Sources)
	if err != nil {
		t.Fatal(err)
	}
	loaded.Origins, loaded.Folder, loaded.Updates = nil, FolderFiles{}, nil
	if !reflect.DeepEqual(rebuilt, loaded) {
		t.Fatalf("rebuilt = %+v\nloaded  = %+v", rebuilt, loaded)
	}
}

func TestFromSourcesDoesNotShareItsInput(t *testing.T) {
	files := validFactory()
	factory, err := FromSources(files)
	if err != nil {
		t.Fatal(err)
	}
	files["prompts/plan.md"] = "changed"
	if factory.Sources["prompts/plan.md"] == "changed" {
		t.Fatal("the factory aliases the map it was built from")
	}
}

func TestFromSourcesReportsEveryFilesProblem(t *testing.T) {
	files := validFactory()
	files["agents/review.md"] = "---\nharness: codex\ncolour: red\n---\nReview.\n"
	files["agents/plan.md"] = "no front matter\n"
	files["automations/broken.md"] = "not an automation\n"
	_, err := FromSources(files)
	if err == nil {
		t.Fatal("a factory with three bad files loaded")
	}
	for _, want := range []string{"agents/plan.md: must start with ---", "agents/review.md: front matter", "colour", "automations/broken.md: "} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to say %q", err, want)
		}
	}
}

func TestFromSourcesValidatesLikeLoad(t *testing.T) {
	for _, test := range []struct {
		name, want string
		change     func(map[string]string)
	}{
		{"no pipelines", "factory has no pipelines", func(files map[string]string) { delete(files, "pipelines/default.yaml") }},
		{"bad pipeline", "at least one step", func(files map[string]string) { files["pipelines/default.yaml"] = "timeout: 5m\n" }},
		{"stray file", "not a factory file", func(files map[string]string) { files["notes.txt"] = "x" }},
		{"nested file", "not a factory file", func(files map[string]string) { files["scripts/a/b.sh"] = "x" }},
		{"bad file name", "invalid file name", func(files map[string]string) { files["prompts/.hidden.md"] = "x" }},
		{"file too big", "must be under 1 MiB", func(files map[string]string) {
			files["pipelines/big.yaml"] = defaultPipeline + "# " + strings.Repeat("x", maxFileBytes)
		}},
		{"automation too big", "must be under 1 MiB", func(files map[string]string) {
			files["automations/big.md"] = nightly + strings.Repeat("x", maxFileBytes)
		}},
		{"too big", "must add up to less than", func(files map[string]string) {
			for i := range 5 {
				files[fmt.Sprintf("scripts/big%d.sh", i)] = strings.Repeat("x", maxFileBytes)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := validFactory()
			test.change(files)
			if _, err := FromSources(files); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want %q", err, test.want)
			}
		})
	}
}

func TestAnAutomationPromptWithAByteThatIsNotTextLoadsAsText(t *testing.T) {
	files := validFactory()
	files["automations/nightly.md"] = "---\nrepo: owner/repo\npipeline: default\n---\nVisit the caf\xe9.\n"
	loaded, err := FromSources(files)
	if err != nil {
		t.Fatal(err)
	}
	if prompt := loaded.Automations[0].Prompt; prompt != "Visit the caf\uFFFD." {
		t.Fatalf("prompt = %q", prompt)
	}
	if loaded.Sources["automations/nightly.md"] != files["automations/nightly.md"] {
		t.Fatal("the source of the automation is not the file as it is")
	}
}
