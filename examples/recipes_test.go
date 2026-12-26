package examples_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

type recipe struct {
	pipeline, heading string
	files             []string
	check             func(t *testing.T, loaded *factory.Factory, pipeline factory.Pipeline)
}

var recipes = []recipe{
	{"cross-model-review", "## Cross-model review", []string{"pipelines/cross-model-review.yaml"}, requireCrossModelReview},
	{"formal-verify", "## Formal checks before the merge", []string{"pipelines/formal-verify.yaml"}, requireFormalVerify},
	{"plan-across-repos", "## Plan a change across repositories", []string{"agents/plan-across-repos.md", "pipelines/plan-across-repos.yaml"}, requirePlanAcrossRepos},
}

func TestEachRecipeLoadsInAnEmptyFolderAsTheGuideInstallsIt(t *testing.T) {
	guide := readDoc(t, "recipes.md")
	for _, recipe := range recipes {
		t.Run(recipe.pipeline, func(t *testing.T) {
			directory := t.TempDir()
			install := strings.ReplaceAll(blockAfter(t, guide, recipe.heading, "sh"), "<source>", repoRoot(t))
			command := exec.CommandContext(t.Context(), "/bin/sh", "-e", "-c", install)
			command.Dir = directory
			command.Env = []string{"PATH=/usr/bin:/bin"}
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s\n%s", err, output, install)
			}

			loaded := loadAsSetupCheck(t, filepath.Join(directory, "factory"), recipe.pipeline)
			if !slices.Equal(loaded.Folder.Adds, recipe.files) || len(loaded.Folder.Replaces) != 0 {
				t.Errorf("the folder adds %v and replaces %v, want it to add only %v", loaded.Folder.Adds, loaded.Folder.Replaces, recipe.files)
			}
			pipeline, ok := loaded.Pipeline(recipe.pipeline)
			if !ok {
				t.Fatalf("no pipeline %s", recipe.pipeline)
			}
			recipe.check(t, loaded, pipeline)
		})
	}
}

func TestEveryFileInTheRecipesFolderBelongsToATestedRecipe(t *testing.T) {
	var want, got []string
	for _, recipe := range recipes {
		for _, file := range recipe.files {
			want = append(want, strings.TrimPrefix(file, "pipelines/"))
		}
	}
	if err := fs.WalkDir(os.DirFS("pipelines"), ".", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			got = append(got, path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("examples/pipelines has %v, want %v", got, want)
	}
}

func TestEachPipelineThatAGuideGivesAFileNameLoads(t *testing.T) {
	guides, err := filepath.Glob(filepath.Join(repoRoot(t), "docs", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	named := regexp.MustCompile("(?s)```yaml\n *# (?:factory/)?(pipelines/[\\w-]+\\.yaml)\n(.*?)\n *```")
	count := 0
	for _, guide := range guides {
		name := filepath.Base(guide)
		for _, match := range named.FindAllStringSubmatch(readDoc(t, name), -1) {
			count++
			t.Run(name+"/"+match[1], func(t *testing.T) {
				directory := t.TempDir()
				writeFactoryFile(t, directory, "agents/plan.md", "---\nharness: claude\n---\nPlan the change.\n")
				writeFactoryFile(t, directory, match[1], match[2]+"\n")
				if loaded := loadAsSetupCheck(t, directory, "default"); len(loaded.Folder.Replaces) != 0 {
					t.Errorf("the example replaces the built-in %v", loaded.Folder.Replaces)
				}
			})
		}
	}
	if count < 5 {
		t.Fatalf("found %d pipelines with a file name in the guides, which means the pattern no longer matches them", count)
	}
}

func TestTheAutomationInTheAutomationGuideLoads(t *testing.T) {
	directory := t.TempDir()
	body := blockAfter(t, readDoc(t, "automations.md"), "## Add an automation to the factory", "markdown")
	writeFactoryFile(t, directory, "automations/dependencies.md", body)
	loaded := loadAsSetupCheck(t, directory, "default", "owner/name")
	if len(loaded.Automations) != 1 || loaded.Automations[0].Schedule == "" || loaded.Automations[0].Prompt == "" {
		t.Errorf("automations = %+v, want one with a schedule and a prompt", loaded.Automations)
	}
}

func requireCrossModelReview(t *testing.T, _ *factory.Factory, pipeline factory.Pipeline) {
	requireSteps(t, pipeline, "checkout", "implement", "review", "revise", "check", "publish", "final-review", "merge-gate", "merge")
	if pipeline.Extends != "default" || pipeline.MergeGateRun != "final-review" {
		t.Errorf("extends %q, and its merge gate run starts at %q, want default and final-review, so the review that the merge reads is its own", pipeline.Extends, pipeline.MergeGateRun)
	}
	for index, want := range map[int]string{2: "review.sh", 3: "revise.sh", 6: "review.sh", 8: "tsune merge --require-gate"} {
		step := pipeline.Steps[index]
		if step.Run != want {
			t.Errorf("step %s runs %q, want %q", step.Name, step.Run, want)
		}
		if want == "review.sh" && (step.Harness != "codex" || step.Model != "gpt-5-codex") {
			t.Errorf("step %s runs on %s with %s, want a second model family", step.Name, step.Harness, step.Model)
		}
	}
}

func requireFormalVerify(t *testing.T, loaded *factory.Factory, pipeline factory.Pipeline) {
	if pipeline.Extends != "default" || !slices.Equal(pipeline.PushGuard.Allow, []string{".tsune/verify/**"}) {
		t.Errorf("extends %q and allows %v, want default and the formal checks of the repository", pipeline.Extends, pipeline.PushGuard.Allow)
	}
	judged, ok := pipeline.MergeGate()
	if !ok {
		t.Fatal("no merge gate run")
	}
	requireSteps(t, judged, "checkout", "merge-gate", "verify", "merge")
	builtIn, _ := loaded.Pipeline("default")
	if judged.Steps[2].Run != "tsune verify" || judged.Steps[3].Run != builtIn.Steps[len(builtIn.Steps)-1].Run {
		t.Errorf("merge gate run = %+v, want tsune verify last before the default merge", judged.Steps)
	}
}

func requirePlanAcrossRepos(t *testing.T, loaded *factory.Factory, pipeline factory.Pipeline) {
	requireSteps(t, pipeline, "checkout", "projects", "plan", "approve", "start-work")
	if pipeline.Steps[1].Run != "tsune checkout --read --all" {
		t.Errorf("projects runs %q, want tsune checkout --read --all", pipeline.Steps[1].Run)
	}
	if got := loaded.StepAgents(pipeline.Steps[2]); len(got) != 1 || got[0].Name != "plan-across-repos" {
		t.Errorf("plan runs %+v, want plan-across-repos", got)
	}
	if gate := pipeline.Steps[3].Gate; gate == nil || gate.Details != "plan.md" {
		t.Errorf("approve gate = %+v, want details=plan.md", gate)
	}
	if trigger := pipeline.Steps[4].Trigger; trigger == nil || trigger.From != "jobs.json" || !slices.Equal(trigger.Pipelines, []string{"default"}) {
		t.Errorf("start-work trigger = %+v, want from jobs.json with pipelines [default]", trigger)
	}
	if pipeline.MergeGateRun != "" || slices.ContainsFunc(pipeline.Steps, func(step runnerv1.Step) bool {
		_, merges := contract.ParseMergeStep(step.Run)
		return merges || strings.Contains(step.Run, "publish") || strings.Contains(step.Run, "pr open")
	}) {
		t.Error("the pipeline opens or merges a pull request of its own")
	}
}

func requireSteps(t *testing.T, pipeline factory.Pipeline, want ...string) {
	t.Helper()
	var got []string
	for _, step := range pipeline.Steps {
		got = append(got, step.Name)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("steps = %v, want %v", got, want)
	}
}

func loadAsSetupCheck(t *testing.T, directory, defaultPipeline string, repositories ...string) *factory.Factory {
	t.Helper()
	loaded, err := factory.LoadFor(factory.Folder{Path: directory, NamedBy: "--dir"}, defaultPipeline, repositories)
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func writeFactoryFile(t *testing.T, directory, path, body string) {
	t.Helper()
	target := filepath.Join(directory, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readDoc(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func blockAfter(t *testing.T, doc, heading, language string) string {
	t.Helper()
	_, section, found := strings.Cut(doc, "\n"+heading+"\n")
	if !found {
		t.Fatalf("no heading %q", heading)
	}
	if next := regexp.MustCompile(`(?m)^#{2,3} `).FindStringIndex(section); next != nil {
		section = section[:next[0]]
	}
	match := regexp.MustCompile("(?ms)^( *)```" + language + "\n(.*?)^ *```$").FindStringSubmatch(section)
	if match == nil {
		t.Fatalf("no %s block under %q", language, heading)
	}
	return regexp.MustCompile("(?m)^"+match[1]).ReplaceAllString(match[2], "")
}
