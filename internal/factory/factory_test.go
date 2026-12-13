package factory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const defaultPipeline = `description: >
  Clone the repository
  and run the tests.
timeout: 30m

steps:
  - name: checkout
    run: gh repo clone "$JIDOKA_REPO" .
    timeout: 5m

  - name: test
    idle_timeout: 20m
    run: |
      go test ./...
`

const nightly = "---\nschedule: \"0 6 * * 1\"\ntimezone: UTC\nrepo: owner/repo\npipeline: default\n---\nCheck the repo.\n"

func validFactory() map[string]string {
	return map[string]string{
		"pipelines/default.yaml": defaultPipeline,
		"automations/nightly.md": nightly,
		"prompts/plan.md":        "Write a plan.\n",
		"scripts/agent.sh":       "#!/bin/sh\nclaude\n",
	}
}

func TestLoadReadsPipelinesAndAutomations(t *testing.T) {
	factory, err := Load(writeFiles(t, validFactory()))
	if err != nil {
		t.Fatal(err)
	}
	pipeline, ok := factory.Pipeline("default")
	if !ok || pipeline.Name != "default" || pipeline.Description != "Clone the repository and run the tests." || pipeline.Timeout != 30*time.Minute || len(pipeline.Steps) != 2 {
		t.Fatalf("pipeline = %+v", pipeline)
	}
	if pipeline.Steps[0] != (runnerv1.Step{Name: "checkout", Run: `gh repo clone "$JIDOKA_REPO" .`, TimeoutMillis: (5 * time.Minute).Milliseconds()}) || pipeline.Steps[1] != (runnerv1.Step{Name: "test", Run: "go test ./...\n", IdleTimeoutMillis: (20 * time.Minute).Milliseconds()}) {
		t.Fatalf("steps = %+v", pipeline.Steps)
	}
	if _, ok := factory.Pipeline("missing"); ok {
		t.Fatal("found a pipeline that is not in the factory")
	}
	automation := factory.Automations[0]
	if automation.Name != "nightly" || automation.Repo != "owner/repo" || automation.Pipeline != "default" || automation.Prompt != "Check the repo." || automation.Cron == nil {
		t.Fatalf("automation = %+v", automation)
	}
	if err := factory.Validate("default", []string{"owner/repo"}); err != nil {
		t.Fatal(err)
	}
	if len(factory.Files) != 2 || factory.Files["prompts/plan.md"] != "Write a plan.\n" || factory.Files["scripts/agent.sh"] != "#!/bin/sh\nclaude\n" {
		t.Fatalf("files = %+v", factory.Files)
	}
}

func TestAgentStepRunsTheAgent(t *testing.T) {
	files := validFactory()
	files["agents/review.md"] = "---\nharness: codex\nmodel: gpt-5\n---\nReview the branch.\n"
	files["pipelines/default.yaml"] = "description: Review.\nsteps:\n  - name: review\n    agent: review\n"
	factory, err := Load(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if step := factory.Pipelines["default"].Steps[0]; step.Run != "jidoka agent review" {
		t.Fatalf("step = %+v", step)
	}
	if agent := factory.Agents["review"]; agent.Harness != "codex" || agent.Model != "gpt-5" || agent.Prompt != "Review the branch." {
		t.Fatalf("agent = %+v", agent)
	}
	if factory.Files["agents/review.md"] != files["agents/review.md"] {
		t.Fatalf("files = %v", factory.Files)
	}
}

func TestPipelineTimeoutIsOptional(t *testing.T) {
	factory, err := Load(writeFiles(t, map[string]string{"pipelines/quick.yaml": "description: Quick.\nsteps:\n  - name: only\n    run: \"true\"\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if pipeline := factory.Pipelines["quick"]; pipeline.Timeout != 0 || pipeline.Steps[0].TimeoutMillis != 0 {
		t.Fatalf("pipeline = %+v", pipeline)
	}
}

func TestLoadAllowsNoAutomations(t *testing.T) {
	files := validFactory()
	delete(files, "automations/nightly.md")
	factory, err := Load(writeFiles(t, files))
	if err != nil || len(factory.Automations) != 0 {
		t.Fatalf("factory = %+v, err = %v", factory, err)
	}
}

func TestLoadRejectsInvalidFactories(t *testing.T) {
	steps := func(body string) string { return "steps:\n" + body }
	automation := func(front string) string { return "---\n" + front + "---\nGo.\n" }
	for _, test := range []struct {
		name, want string
		change     func(map[string]string)
	}{
		{"no pipelines", "no pipelines", func(files map[string]string) { delete(files, "pipelines/default.yaml") }},
		{"no steps", "at least one step", func(files map[string]string) { files["pipelines/default.yaml"] = "timeout: 5m\n" }},
		{"bad step name", "invalid name", func(files map[string]string) {
			files["pipelines/default.yaml"] = steps("  - name: Build It\n    run: \"true\"\n")
		}},
		{"step twice", "listed twice", func(files map[string]string) {
			files["pipelines/default.yaml"] = steps("  - name: build\n    run: \"true\"\n  - name: build\n    run: \"true\"\n")
		}},
		{"empty run", "give it agent or run", func(files map[string]string) {
			files["pipelines/default.yaml"] = steps("  - name: build\n    run: \" \"\n")
		}},
		{"bad timeout", "positive duration", func(files map[string]string) {
			files["pipelines/default.yaml"] = "timeout: soon\n" + steps("  - name: b\n    run: \"true\"\n")
		}},
		{"bad queue timeout", "queue_timeout must be a positive duration", func(files map[string]string) {
			files["pipelines/default.yaml"] = "queue_timeout: -1m\n" + steps("  - name: b\n    run: \"true\"\n")
		}},
		{"agent and run", "agent or run, not both", func(files map[string]string) {
			files["agents/work.md"] = "---\nharness: claude\n---\nWork.\n"
			files["pipelines/default.yaml"] = steps("  - name: b\n    agent: work\n    run: \"true\"\n")
		}},
		{"missing agent", `agent "work" is not in agents/`, func(files map[string]string) {
			files["pipelines/default.yaml"] = steps("  - name: b\n    agent: work\n")
		}},
		{"unknown harness", "harness must be one of acp, agy, claude, codex, pi", func(files map[string]string) {
			files["agents/work.md"] = "---\nharness: gemini\n---\nWork.\n"
		}},
		{"no description", "add a description", func(files map[string]string) {
			files["pipelines/default.yaml"] = "steps:\n  - name: b\n    run: \"true\"\n"
		}},
		{"bad step timeout", "step b: timeout", func(files map[string]string) {
			files["pipelines/default.yaml"] = steps("  - name: b\n    run: \"true\"\n    timeout: -1m\n")
		}},
		{"unknown key", "unknown key needs", func(files map[string]string) {
			files["pipelines/default.yaml"] = steps("  - name: b\n    run: \"true\"\n    needs: a\n")
		}},
		{"old TOML pipeline", "is TOML, and Jidoka now reads YAML", func(files map[string]string) {
			files["pipelines/old.toml"] = "[[steps]]\nname = \"b\"\nrun = \"true\"\n"
		}},
		{"no front matter", "front matter", func(files map[string]string) { files["automations/nightly.md"] = "Just a prompt\n" }},
		{"TOML front matter", "Jidoka now reads YAML between --- lines", func(files map[string]string) {
			files["automations/nightly.md"] = "+++\nrepo = \"x\"\n+++\nGo.\n"
		}},
		{"unclosed front matter", "not closed", func(files map[string]string) { files["automations/nightly.md"] = "---\nrepo: x\n" }},
		{"bad cron", "", func(files map[string]string) {
			files["automations/nightly.md"] = automation("schedule: nope\ntimezone: UTC\nrepo: o/r\npipeline: default\n")
		}},
		{"no repo", "repo and pipeline", func(files map[string]string) {
			files["automations/nightly.md"] = automation("schedule: \"0 6 * * 1\"\ntimezone: UTC\npipeline: default\n")
		}},
		{"old agent key", "unknown key agent", func(files map[string]string) {
			files["automations/nightly.md"] = automation("schedule: \"0 6 * * 1\"\ntimezone: UTC\nrepo: o/r\nagent: default\n")
		}},
		{"empty automation prompt", "prompt is empty", func(files map[string]string) {
			files["automations/nightly.md"] = "---\nschedule: \"0 6 * * 1\"\ntimezone: UTC\nrepo: o/r\npipeline: default\n---\n\n"
		}},
		{"bad script name", "invalid file name", func(files map[string]string) { files["scripts/.hidden"] = "x" }},
		{"script directory", "regular file", func(files map[string]string) { files["scripts/nested/run.sh"] = "x" }},
		{"too many file bytes", "add up to less than", func(files map[string]string) {
			for _, name := range []string{"a", "b", "c", "d", "e"} {
				files["prompts/"+name+".md"] = strings.Repeat("x", 1<<20-1)
			}
		}},
		{"unknown extends base", `extends unknown pipeline "missing"`, func(files map[string]string) {
			files["pipelines/neon.yaml"] = "description: Neon.\nextends: missing\n"
		}},
		{"self extends cycle", "extends cycle: loop -> loop", func(files map[string]string) {
			files["pipelines/loop.yaml"] = "description: Loop.\nextends: loop\n"
		}},
		{"two-pipeline extends cycle", "extends cycle: a -> b -> a", func(files map[string]string) {
			files["pipelines/a.yaml"] = "description: A.\nextends: b\n"
			files["pipelines/b.yaml"] = "description: B.\nextends: a\n"
		}},
		{"three-pipeline extends cycle", "extends cycle: a -> b -> c -> a", func(files map[string]string) {
			files["pipelines/a.yaml"] = "description: A.\nextends: b\n"
			files["pipelines/b.yaml"] = "description: B.\nextends: c\n"
			files["pipelines/c.yaml"] = "description: C.\nextends: a\n"
		}},
		{"invalid pipeline harness", "harness must be one of agy, claude, codex, pi", func(files map[string]string) {
			files["pipelines/default.yaml"] = "description: Bad.\nharness: gemini\n" + steps("  - name: b\n    run: \"true\"\n")
		}},
		{"invalid step harness", "step b: harness must be one of agy, claude, codex, pi", func(files map[string]string) {
			files["pipelines/default.yaml"] = "description: Bad.\n" + steps("  - name: b\n    run: \"true\"\n    harness: gemini\n")
		}},
		{"pipeline harness acp", "an override cannot switch to acp, as it has no command to give", func(files map[string]string) {
			files["pipelines/default.yaml"] = "description: Bad.\nharness: acp\n" + steps("  - name: b\n    run: \"true\"\n")
		}},
		{"acp agent without a command", "harness acp needs command:", func(files map[string]string) {
			files["agents/work.md"] = "---\nharness: acp\n---\nWork.\n"
		}},
		{"extends step override not in base", `step typo: not in base pipeline "default"`, func(files map[string]string) {
			files["pipelines/neon.yaml"] = "description: Neon.\nextends: default\nsteps:\n  - name: typo\n    harness: agy\n"
		}},
		{"extends step empty run", "step checkout: give it agent or run", func(files map[string]string) {
			files["pipelines/neon.yaml"] = "description: Neon.\nextends: default\nsteps:\n  - name: checkout\n    run: \" \"\n"
		}},
		{"extends step agent and run", "step checkout: give it agent or run, not both", func(files map[string]string) {
			files["agents/work.md"] = "---\nharness: claude\n---\nWork.\n"
			files["pipelines/neon.yaml"] = "description: Neon.\nextends: default\nsteps:\n  - name: checkout\n    agent: work\n    run: \"true\"\n"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := validFactory()
			test.change(files)
			if _, err := Load(writeFiles(t, files)); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestLoadRejectsSymlinkedPipeline(t *testing.T) {
	root := writeFiles(t, validFactory())
	path := filepath.Join(root, "pipelines", "default.yaml")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/hosts", path); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("error = %v", err)
	}
}

func TestValidateChecksConfigurationReferences(t *testing.T) {
	factory, err := Load(writeFiles(t, validFactory()))
	if err != nil {
		t.Fatal(err)
	}
	if err := factory.Validate("missing", []string{"owner/repo"}); err == nil || !strings.Contains(err.Error(), "default_pipeline") {
		t.Fatalf("error = %v", err)
	}
	if err := factory.Validate("default", []string{"owner/other"}); err == nil || !strings.Contains(err.Error(), "github.repositories") {
		t.Fatalf("error = %v", err)
	}
	factory.Automations[0].Pipeline = "ghost"
	if err := factory.Validate("default", []string{"owner/repo"}); err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("error = %v", err)
	}
}

func TestValidateReportsEveryProblem(t *testing.T) {
	factory, err := Load(writeFiles(t, validFactory()))
	if err != nil {
		t.Fatal(err)
	}
	factory.Automations[0].Pipeline = "ghost"
	err = factory.Validate("missing", []string{"owner/other"})
	for _, want := range []string{`default_pipeline "missing"`, `pipeline "ghost"`, "github.repositories"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to say %q", err, want)
		}
	}
}

// The default pipeline merges only when github.auto_merge is on, so its
// description must not promise a merge.
func TestShippedDefaultPipelineSaysMergingNeedsAutoMerge(t *testing.T) {
	factory, err := Load(filepath.Join("..", "..", "examples", "factory"))
	if err != nil {
		t.Fatal(err)
	}
	pipeline, ok := factory.Pipeline("default")
	if !ok {
		t.Fatal("no default pipeline")
	}
	if !strings.Contains(pipeline.Description, "when github.auto_merge is on") {
		t.Fatalf("description = %q", pipeline.Description)
	}
}
