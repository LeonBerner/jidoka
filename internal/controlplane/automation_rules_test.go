package controlplane_test

import (
	"reflect"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"go.yaml.in/yaml/v3"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
)

func automationFile(t *testing.T, spec *jidokav1.AutomationSpec) string {
	t.Helper()
	front := map[string]any{}
	set := func(key, value string) {
		if value != "" {
			front[key] = value
		}
	}
	budget := func(key string, given *jidokav1.Budget) {
		if given == nil {
			return
		}
		units := map[string]any{}
		if given.Tokens != nil {
			units["tokens"] = *given.Tokens
		}
		if given.Usd != nil {
			units["usd"] = *given.Usd
		}
		front[key] = units
	}
	set("repo", spec.Repository)
	set("base_branch", spec.BaseBranch)
	set("pipeline", spec.Pipeline)
	set("schedule", spec.Schedule)
	set("timezone", spec.Timezone)
	spec.Options.ProtoReflect().Range(func(option protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		set(string(option.Name()), value.String())
		return true
	})
	budget("budget", spec.Budget)
	budget("daily_budget", spec.DailyBudget)
	if spec.RunsOn != nil {
		front["runs_on"] = spec.RunsOn
	}
	if spec.Inputs != nil {
		front["vars"] = spec.Inputs
	}
	written, err := yaml.Marshal(front)
	if err != nil {
		t.Fatal(err)
	}
	return "---\n" + string(written) + "---\n" + spec.Prompt + "\n"
}

func TestAFileAndTheAPITakeTheSameAutomations(t *testing.T) {
	sources := map[string]string{
		"agents/work.md":         "---\nharness: claude\n---\nWork.\n",
		"pipelines/default.yaml": "description: Work.\nsteps:\n  - name: work\n    agent: work\n",
		"pipelines/deploy.yaml":  "description: Deploy.\ninputs:\n  environment:\n    description: Where to.\n  notes:\n    description: What to say.\n    default: none\nsteps:\n  - name: deploy\n    run: make deploy\n",
	}
	loaded, err := factory.FromSources(sources)
	if err != nil {
		t.Fatal(err)
	}
	p := planetest.Start(t, planetest.Options{Factory: loaded})
	fromFile := func(name string, spec *jidokav1.AutomationSpec) (factory.Automation, error) {
		sources["automations/"+name+".md"] = automationFile(t, spec)
		defer delete(sources, "automations/"+name+".md")
		loaded, err := factory.FromSources(sources)
		if err != nil {
			return factory.Automation{}, err
		}
		return loaded.Automations[0], loaded.Validate("default", []string{planetest.Repository})
	}
	everyField := &jidokav1.AutomationSpec{
		Repository: planetest.Repository, BaseBranch: "release/1.2", Pipeline: "deploy", Prompt: "Deploy it.", Schedule: "0 9 * * mon-fri", Timezone: "Europe/Berlin",
		Options: &jidokav1.AgentOptions{Harness: new("claude"), Model: new("opus"), Effort: new("high"), Advisor: new("fable")}, RunsOn: []string{"gpu", "linux"}, Inputs: map[string]string{"environment": "staging"},
		Budget: &jidokav1.Budget{Tokens: new(int64(300_000))}, DailyBudget: &jidokav1.Budget{Usd: new(20.0)},
	}
	for _, message := range []proto.Message{everyField, everyField.Options} {
		fields := message.ProtoReflect().Descriptor().Fields()
		for i := range fields.Len() {
			if field := fields.Get(i); !message.ProtoReflect().Has(field) {
				t.Fatalf("the case of every field does not set %s", field.Name())
			}
		}
	}

	type change = func(*jidokav1.AutomationSpec)
	for _, test := range []struct {
		title, name string
		change      change
		refusal     string
	}{
		{"the least", "a", func(*jidokav1.AutomationSpec) {}, ""},
		{"every field", "b", func(spec *jidokav1.AutomationSpec) { proto.Merge(spec, everyField); spec.Prompt = "Deploy it." }, ""},
		{"spaces around words", "c", func(spec *jidokav1.AutomationSpec) {
			spec.Pipeline, spec.Prompt = " default ", "\n  Work. \n"
			spec.Options = &jidokav1.AgentOptions{Harness: new(" codex "), Model: new(" gpt-5-codex "), Effort: new(" ultra ")}
			spec.Schedule, spec.Timezone = "  0  9 * * *", " UTC "
		}, ""},
		{"labels in no form", "d", func(spec *jidokav1.AutomationSpec) { spec.RunsOn = []string{" GPU ", "linux", "gpu"} }, ""},
		{"no labels and no inputs", "e", func(spec *jidokav1.AutomationSpec) { spec.RunsOn, spec.Inputs = []string{}, map[string]string{} }, ""},
		{"an optional input left empty", "f", func(spec *jidokav1.AutomationSpec) {
			spec.Pipeline, spec.Inputs = "deploy", map[string]string{"environment": "staging", "notes": ""}
		}, ""},
		{"a repository in other letters", "h", func(spec *jidokav1.AutomationSpec) { spec.Repository = "Owner/Repo" }, ""},
		{"a budget of nothing", "g", func(spec *jidokav1.AutomationSpec) { spec.Budget = &jidokav1.Budget{Tokens: new(int64(0))} }, ""},

		{"a name with a space", "a b", func(*jidokav1.AutomationSpec) {}, "name"},
		{"spaces around the name", " x ", func(*jidokav1.AutomationSpec) {}, "name"},
		{"a name that starts with a hyphen", "-a", func(*jidokav1.AutomationSpec) {}, "name"},
		{"no repository", "x", func(spec *jidokav1.AutomationSpec) { spec.Repository = "" }, "repo and pipeline are required"},
		{"a repository that is not connected", "x", func(spec *jidokav1.AutomationSpec) { spec.Repository = "owner/other" }, `"owner/other" is not connected`},
		{"spaces around the repository", "x", func(spec *jidokav1.AutomationSpec) { spec.Repository = " owner/repo " }, `" owner/repo " is not connected`},
		{"a base branch that Git refuses", "x", func(spec *jidokav1.AutomationSpec) { spec.BaseBranch = "-bad" }, "base_branch"},
		{"no pipeline", "x", func(spec *jidokav1.AutomationSpec) { spec.Pipeline = " " }, "repo and pipeline are required"},
		{"an unknown pipeline", "x", func(spec *jidokav1.AutomationSpec) { spec.Pipeline = "ghost" }, `pipeline "ghost" does not exist`},
		{"no prompt", "x", func(spec *jidokav1.AutomationSpec) { spec.Prompt = " \n" }, "prompt is empty"},
		{"an unknown harness", "x", func(spec *jidokav1.AutomationSpec) { spec.Options = &jidokav1.AgentOptions{Harness: new("gemini")} }, "harness must be one of"},
		{"a harness that needs a command", "x", func(spec *jidokav1.AutomationSpec) { spec.Options = &jidokav1.AgentOptions{Harness: new("acp")} }, "cannot switch to acp"},
		{"a model that is a flag", "x", func(spec *jidokav1.AutomationSpec) { spec.Options = &jidokav1.AgentOptions{Model: new("--yolo")} }, "model must be"},
		{"an effort that the harness does not take", "x", func(spec *jidokav1.AutomationSpec) {
			spec.Options = &jidokav1.AgentOptions{Harness: new("claude"), Effort: new("ultra")}
		}, "effort on harness claude"},
		{"an effort that the pipeline's agent does not take", "x", func(spec *jidokav1.AutomationSpec) { spec.Options = &jidokav1.AgentOptions{Effort: new("ultra")} }, "effort on harness claude"},
		{"an advisor for a harness without one", "x", func(spec *jidokav1.AutomationSpec) {
			spec.Options = &jidokav1.AgentOptions{Harness: new("codex"), Advisor: new("opus")}
		}, "no advisor setting"},
		{"a label with a space", "x", func(spec *jidokav1.AutomationSpec) { spec.RunsOn = []string{"big gpu"} }, "runs_on: invalid label"},
		{"no value for a required input", "x", func(spec *jidokav1.AutomationSpec) { spec.Pipeline = "deploy" }, "missing required vars: environment"},
		{"an input that the pipeline does not have", "x", func(spec *jidokav1.AutomationSpec) { spec.Inputs = map[string]string{"bogus": "1"} }, "unknown vars: bogus"},
		{"an input that is too long", "x", func(spec *jidokav1.AutomationSpec) {
			spec.Pipeline, spec.Inputs = "deploy", map[string]string{"environment": strings.Repeat("a", factory.MaxInputBytes+1)}
		}, "must be at most"},
		{"a schedule that is no cron line", "x", func(spec *jidokav1.AutomationSpec) { spec.Schedule, spec.Timezone = "daily", "UTC" }, "exactly five fields"},
		{"a schedule that never comes", "x", func(spec *jidokav1.AutomationSpec) { spec.Schedule, spec.Timezone = "0 0 30 2 *", "UTC" }, "no possible occurrence"},
		{"a schedule with no time zone", "x", func(spec *jidokav1.AutomationSpec) { spec.Schedule = "0 9 * * *" }, "timezone is required"},
		{"a time zone with no schedule", "x", func(spec *jidokav1.AutomationSpec) { spec.Timezone = "UTC" }, "timezone requires schedule"},
		{"an unknown time zone", "x", func(spec *jidokav1.AutomationSpec) { spec.Schedule, spec.Timezone = "0 9 * * *", "Mars/Base" }, "Mars/Base"},
		{"an empty budget", "x", func(spec *jidokav1.AutomationSpec) { spec.Budget = &jidokav1.Budget{} }, "budget: give tokens, usd or both"},
		{"a budget below zero", "x", func(spec *jidokav1.AutomationSpec) { spec.Budget = &jidokav1.Budget{Tokens: new(int64(-1))} }, "budget: tokens must be from 0 up"},
		{"an empty daily budget", "x", func(spec *jidokav1.AutomationSpec) { spec.DailyBudget = &jidokav1.Budget{} }, "daily_budget: give tokens, usd or both"},
	} {
		t.Run(test.title, func(t *testing.T) {
			spec := onDefault("Work.")
			test.change(spec)
			file, fileErr := fromFile(test.name, spec)
			created, apiErr := createAutomation(t, p, test.name, spec)
			if test.refusal != "" {
				if fileErr == nil || !strings.Contains(fileErr.Error(), test.refusal) {
					t.Errorf("a file: err = %v, want %q", fileErr, test.refusal)
				}
				if planetest.CodeOf(apiErr) != connect.CodeInvalidArgument || !strings.Contains(apiErr.Error(), test.refusal) {
					t.Errorf("the API: err = %v, want %q", apiErr, test.refusal)
				}
				return
			}
			if fileErr != nil || apiErr != nil {
				t.Fatalf("a file: err = %v, the API: err = %v", fileErr, apiErr)
			}
			saved, err := p.Stores.Factory.Automation(t.Context(), test.name)
			if err != nil {
				t.Fatal(err)
			}
			if !saved.Saved || file.Saved {
				t.Errorf("saved = %v for the API and %v for a file", saved.Saved, file.Saved)
			}
			if saved.Repo != planetest.Repository {
				t.Errorf("the API saved the repository %q, not the listed %q", saved.Repo, planetest.Repository)
			}
			if test.title == "every field" && !proto.Equal(created.GetSpec(), spec) {
				t.Errorf("the API returned %v\nit got %v", created.GetSpec(), spec)
			}
			saved.Saved, saved.CreatedBy, saved.Repo = file.Saved, file.CreatedBy, file.Repo
			if !reflect.DeepEqual(saved, file) {
				t.Errorf("the API saved %+v\nthe file says %+v", saved, file)
			}
		})
	}
}
