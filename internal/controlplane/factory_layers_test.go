package controlplane_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/factory"
)

const (
	builtInRules  = "prompts/rules.md"
	builtInScript = "scripts/checkout.sh"
)

func builtIn(t *testing.T, path string) string {
	t.Helper()
	body, err := fs.ReadFile(factory.Shipped(), path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func startWithoutFolder(t *testing.T) *reloadable {
	t.Helper()
	files := factoryFiles(t.TempDir())
	files.configure(t, withSections("server:\n  listen: 127.0.0.1:0\n"))
	return &reloadable{Plane: files.start(t, planetest.Options{}), files: files}
}

func (r *reloadable) unchanged(t *testing.T, when string) {
	t.Helper()
	if changes := r.onDisk(t); !proto.Equal(changes, &tsunev1.GetFactoryChangesResponse{}) {
		t.Errorf("%s, the changes are %v, want none", when, changes)
	}
	if _, err := startEval(t, r.Plane, &tsunev1.StartEvalRequest{CandidateOnDisk: true}); planetest.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "has not changed") {
		t.Errorf("%s, an eval of the files on disk = %v, want it to say that nothing changed", when, err)
	}
	if reloaded := r.reload(t); len(reloaded.Changed) != 0 {
		t.Errorf("%s, a reload = %v, want no change", when, reloaded)
	}
}

func (r *reloadable) onlyChange(t *testing.T, path string, kind tsunev1.FactoryFileChangeKind) *tsunev1.GetFactoryChangesResponse {
	t.Helper()
	changes := r.onDisk(t)
	if len(changes.Files) != 1 || changes.Files[0].Path != path || changes.Files[0].Kind != kind || changes.Problem != "" || changes.Candidate == "" {
		t.Fatalf("changes = %v, want %s of %s alone", changes, kind, path)
	}
	return changes
}

func TestABuiltInFileThatIsNotInTheFolderIsNoChange(t *testing.T) {
	r := startWithoutFolder(t)
	r.unchanged(t, "with no folder")
	r.files.write(t, builtInRules, builtIn(t, builtInRules))
	r.unchanged(t, "with a copy of a built-in file")
	if err := os.RemoveAll(r.files.path("")); err != nil {
		t.Fatal(err)
	}
	r.unchanged(t, "with the folder removed")
}

func TestAFileThatReplacesABuiltInOneIsAChangeOfIt(t *testing.T) {
	const changed = tsunev1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_CHANGED
	r := startWithoutFolder(t)
	firstLine, _, _ := strings.Cut(builtIn(t, builtInRules), "\n")

	r.files.write(t, builtInRules, "Our rules.\n")
	changes := r.onlyChange(t, builtInRules, changed)
	if diff := changes.Files[0].Diff; !strings.Contains(diff, "\n-"+firstLine+"\n") || !strings.Contains(diff, "\n+Our rules.\n") {
		t.Errorf("diff = %s, want one from the built-in file to the new one", diff)
	}
	if !slices.Contains(changes.Pipelines, "default") {
		t.Errorf("the change touches %v, want the built-in default pipeline too", changes.Pipelines)
	}
	if reloaded := r.reload(t); !slices.Equal(reloaded.Changed, []string{"prompt updated: rules.md"}) {
		t.Errorf("reload = %v, want the prompt updated", reloaded)
	}
	r.unchanged(t, "after the reload")

	r.files.remove(t, builtInRules)
	changes = r.onlyChange(t, builtInRules, changed)
	if diff := changes.Files[0].Diff; !strings.Contains(diff, "\n-Our rules.\n") || !strings.Contains(diff, "\n+"+firstLine+"\n") {
		t.Errorf("diff = %s, want one back to the built-in file", diff)
	}
	if reloaded := r.reload(t); !slices.Equal(reloaded.Changed, []string{"prompt updated: rules.md"}) {
		t.Errorf("reload = %v, want the built-in prompt back", reloaded.Changed)
	}
}

func TestAReloadLogsWhatComesFromTheFolder(t *testing.T) {
	r := startWithoutFolder(t)
	r.Log.Forget()
	r.files.write(t, builtInRules, "Our rules.\n")
	r.reload(t)
	if want := "tsune: 1 file from " + r.files.path("") + ": replaces " + builtInRules + "\n"; strings.Count(r.Log.String(), want) != 1 {
		t.Errorf("the log = %q, want the line %q", r.Log, want)
	}
}

func TestAnUneditedCopyOfAnOlderVersionGetsNoWarning(t *testing.T) {
	const older = "The rules of an older version.\n"
	t.Setenv("GH_TOKEN", "ghp_testtoken")
	r := startWithoutFolder(t)
	r.Log.Forget()
	r.files.write(t, builtInRules, older)
	r.files.write(t, "manifest.yaml", fmt.Sprintf("files:\n    %s: sha256:%x\n", builtInRules, sha256.Sum256([]byte(older))))
	r.changes(t, "prompt updated: rules.md")
	if strings.Contains(r.Log.String(), "warning") {
		t.Errorf("the log of the reload = %q, want no warning", r.Log)
	}
	if found := check(getSetup(t, r.Plane, false), "Factory"); found.Name != "" {
		t.Errorf("the setup page has the check %v, and nothing on it can fix the copy", found)
	}
}

func TestTheAPISaysNothingAboutCopiesOfBuiltInFiles(t *testing.T) {
	for _, removed := range []struct {
		message proto.Message
		field   protoreflect.Name
		number  protoreflect.FieldNumber
	}{
		{&tsunev1.ReloadResponse{}, "factory_warning", 3},
		{&tsunev1.ListPipelinesResponse{}, "factory_updates", 3},
		{&tsunev1.Setup{}, "factory_updates", 5},
	} {
		message := removed.message.ProtoReflect().Descriptor()
		if message.Fields().ByName(removed.field) != nil {
			t.Errorf("%s still has %s, which nothing can fill", message.Name(), removed.field)
		}
		if !message.ReservedNames().Has(removed.field) || !message.ReservedRanges().Has(removed.number) {
			t.Errorf("%s does not reserve %s and its number %d, so an older tsune reload could read a later field as this one", message.Name(), removed.field, removed.number)
		}
	}
	for _, name := range []protoreflect.FullName{"tsune.v1.FactoryUpdate", "tsune.v1.FactoryFileStatus"} {
		if _, err := protoregistry.GlobalFiles.FindDescriptorByName(name); !errors.Is(err, protoregistry.NotFound) {
			t.Errorf("the API still has %s, and no field uses it", name)
		}
	}
}

func TestAFileOfThePersonAloneIsAddedAndRemoved(t *testing.T) {
	r := startWithoutFolder(t)
	r.files.write(t, "pipelines/ours.yaml", "description: Ours.\nextends: default\n")
	changes := r.onlyChange(t, "pipelines/ours.yaml", tsunev1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_ADDED)
	if !slices.Equal(changes.Pipelines, []string{"ours"}) {
		t.Errorf("the change touches %v, want the new pipeline alone", changes.Pipelines)
	}
	r.changes(t, "pipeline added: ours")
	if ours := r.pipeline(t, "ours"); ours == nil || len(ours.Steps) != len(r.pipeline(t, "default").Steps) {
		t.Errorf("ours = %v, want the steps of the built-in default", ours)
	}
	r.files.remove(t, "pipelines/ours.yaml")
	r.onlyChange(t, "pipelines/ours.yaml", tsunev1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_REMOVED)
	r.changes(t, "pipeline removed: ours")
}

func TestAFolderThatCannotBeReadKeepsTheFactoryThatRuns(t *testing.T) {
	r := startWithoutFolder(t)
	r.files.write(t, "agents/implement.md", "---\nharness: codex\n---\nOur way.\n")
	r.changes(t, "agent updated: implement")
	if err := os.RemoveAll(r.files.path("agents")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), r.files.path("agents")); err != nil {
		t.Fatal(err)
	}

	if changes := r.onDisk(t); !strings.Contains(changes.Problem, "agents") || strings.Contains(changes.Problem, string(r.files)) || len(changes.Files) != 0 || changes.Candidate != "" {
		t.Errorf("changes = %v, want only the problem with agents", changes)
	}
	if _, err := startEval(t, r.Plane, &tsunev1.StartEvalRequest{CandidateOnDisk: true}); planetest.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "cannot be read") {
		t.Errorf("an eval of the files on disk = %v, want it to say that they cannot be read", err)
	}
	r.refuses(t, "agents")
	agents := planetest.Must(t, r.Operator.Agents.ListAgents, &tsunev1.ListAgentsRequest{}).Agents
	if !slices.ContainsFunc(agents, func(agent *tsunev1.Agent) bool {
		return agent.Name == "implement" && agent.Options.GetHarness() == "codex"
	}) {
		t.Errorf("agents = %v, want the person's implement agent to stay", agents)
	}
}

func TestAFolderThatTheConfigNamesMustStayThere(t *testing.T) {
	for _, name := range []string{"ours", "factory"} {
		t.Run(name, func(t *testing.T) {
			files := factoryFiles(t.TempDir())
			files.configure(t, withSections("server:\n  listen: 127.0.0.1:0\n  factory: "+name+"\n"))
			put(t, filepath.Join(string(files), name, "prompts", "rules.md"), "Our rules.\n")
			r := &reloadable{Plane: files.start(t, planetest.Options{}), files: files}
			r.unchanged(t, "with the folder in place")

			if err := os.Rename(filepath.Join(string(files), name), filepath.Join(string(files), "moved")); err != nil {
				t.Fatal(err)
			}
			want := name + " does not exist"
			if changes := r.onDisk(t); !strings.Contains(changes.Problem, want) || strings.Contains(changes.Problem, string(files)) || changes.Candidate != "" || len(changes.Files) != 0 {
				t.Errorf("changes = %v, want only the problem with the folder", changes)
			}
			r.refuses(t, want)
			r.refuses(t, "remove server.factory")
			if _, err := startEval(t, r.Plane, &tsunev1.StartEvalRequest{CandidateOnDisk: true}); planetest.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), want) {
				t.Errorf("an eval of the files on disk = %v, want it to name the folder", err)
			}
		})
	}
}

func TestAMisnamedFileOfTheFolderChangesNothingAndIsNamed(t *testing.T) {
	for name, test := range map[string]struct {
		path  string
		names []string
	}{
		"a pipeline with another extension": {"pipelines/default.yml", []string{"pipelines/default.yml"}},
		"a folder with another name":        {"prompt/rules.md", []string{"prompt"}},
		"a prompt in another case":          {"prompts/Rules.md", []string{"prompts/Rules.md", builtInRules}},
	} {
		t.Run(name, func(t *testing.T) {
			r := startWithoutFolder(t)
			r.files.write(t, test.path, "Our rules.\n")
			changes := r.onDisk(t)
			_, evalErr := startEval(t, r.Plane, &tsunev1.StartEvalRequest{CandidateOnDisk: true})
			if evalErr == nil || changes.Candidate != "" || strings.Contains(changes.Problem, string(r.files)) {
				t.Fatalf("changes = %v, and an eval of the files on disk = %v, want both to refuse the folder", changes, evalErr)
			}
			for _, want := range test.names {
				if !strings.Contains(changes.Problem, want) || !strings.Contains(evalErr.Error(), want) {
					t.Errorf("the problem is %q and an eval says %v, want %s in both", changes.Problem, evalErr, want)
				}
				r.refuses(t, want)
			}
		})
	}
}

func TestAJobKeepsTheBuiltInFilesThatItStartedWith(t *testing.T) {
	r := startWithoutFolder(t)
	runner := r.NewRunner(t, "runner-1")
	runner.Hello = laptop("claude")
	before := r.start(t, "before", "")
	r.files.write(t, builtInRules, "Our rules.\n")
	r.changes(t, "prompt updated: rules.md")
	after := r.start(t, "after", "")

	for _, want := range []struct{ job, rules string }{{before.Id, builtIn(t, builtInRules)}, {after.Id, "Our rules.\n"}} {
		run := runner.Next(t)
		if run.JobID != want.job || run.Files[builtInRules] != want.rules || run.Files[builtInScript] != builtIn(t, builtInScript) {
			t.Fatalf("the run of %s has the rules %.40q, want job %s with %.40q and the built-in scripts", run.JobID, run.Files[builtInRules], want.job, want.rules)
		}
		runner.Complete(t, run.RunID, planetest.Succeeded("Done."))
	}
}

func (r *reloadable) evaluable(t *testing.T, runner *planetest.Runner) string {
	t.Helper()
	job := r.start(t, "original", "")
	completion := planetest.Succeeded("Done.")
	completion.Report.Outcome = runnerv1.OutcomeNoChange
	completion.Change = &runnerv1.Change{BaseSHA: strings.Repeat("f", 40)}
	runner.Complete(t, runner.Next(t).RunID, completion)
	return r.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_DONE).Job.Id
}

func TestAnEvalOfTheFolderCarriesTheBuiltInFilesToo(t *testing.T) {
	r := startWithoutFolder(t)
	runner := r.NewRunner(t, "runner-1")
	runner.Hello = laptop("claude")
	original := r.evaluable(t, runner)
	r.files.write(t, builtInRules, "Our rules.\n")

	started, err := startEval(t, r.Plane, &tsunev1.StartEvalRequest{CandidateOnDisk: true})
	if err != nil || len(started.Jobs) != 1 || started.Jobs[0].OriginalJobId != original {
		t.Fatalf("started = %v, %v, want a replay of %s", started, err, original)
	}
	run := runner.Next(t)
	if run.JobID != started.Jobs[0].EvalJobId || run.Files[builtInRules] != "Our rules.\n" || run.Files[builtInScript] != builtIn(t, builtInScript) {
		t.Fatalf("the replay is run %+v, want the person's rules over the built-in files", run)
	}
}

func TestAnEvalOfSentFilesGetsNoBuiltInFileAdded(t *testing.T) {
	r := startWithoutFolder(t)
	runner := r.NewRunner(t, "runner-1")
	runner.Hello = laptop("claude")
	original := r.evaluable(t, runner)

	sent := candidate("The whole candidate.")
	started, err := startEval(t, r.Plane, &tsunev1.StartEvalRequest{FactoryFiles: sent, JobIds: []string{original}})
	if err != nil {
		t.Fatal(err)
	}
	run := runner.Next(t)
	if run.JobID != started.Jobs[0].EvalJobId || len(run.Files) != 0 || len(run.Steps) != 1 {
		t.Fatalf("the replay has %d steps and %d files, want what the caller sent: 1 step and no file", len(run.Steps), len(run.Files))
	}
}

func TestSentFilesThatDifferOnlyInCaseAreRefused(t *testing.T) {
	r := startWithoutFolder(t)
	sent := candidate("The whole candidate.")
	sent["prompts/merge-policy.md"], sent["prompts/Merge-Policy.md"] = "Refuse.\n", "Allow.\n"
	_, err := startEval(t, r.Plane, &tsunev1.StartEvalRequest{FactoryFiles: sent, JobIds: []string{"j_missing"}})
	if planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "prompts/merge-policy.md") || !strings.Contains(err.Error(), "prompts/Merge-Policy.md") {
		t.Fatalf("err = %v, want INVALID_ARGUMENT that names both files", err)
	}
}
