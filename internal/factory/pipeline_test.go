package factory

import (
	"io/fs"
	"strings"
	"testing"
)

func TestLoadPipelinesDirectory(t *testing.T) {
	t.Run("pipelines directory only", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"pipelines/default.yaml": defaultPipeline,
			"pipelines/fast.yaml":    "description: Fast pipeline.\nextends: default\n",
			"automations/nightly.md": "---\nschedule: \"0 6 * * 1\"\ntimezone: UTC\nrepo: owner/repo\npipeline: fast\n---\nCheck the repo.\n",
		})
		loaded, err := Load(dir)
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if p, ok := loaded.Pipeline("default"); !ok || p.Name != "default" {
			t.Fatalf("Pipeline(default) = %+v, %v", p, ok)
		}
		if p, ok := loaded.Pipeline("fast"); !ok || p.Extends != "default" {
			t.Fatalf("Pipeline(fast) = %+v, %v", p, ok)
		}
		if len(loaded.Automations) != 1 || loaded.Automations[0].Pipeline != "fast" {
			t.Fatalf("Automations = %+v", loaded.Automations)
		}
		if err := loaded.Validate("default", []string{"owner/repo"}); err != nil {
			t.Fatalf("Validate() error = %v", err)
		}
	})

	t.Run("rejects TOML file in pipelines directory", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"pipelines/old.toml": "[[steps]]\nname = \"b\"\nrun = \"true\"\n",
		})
		_, err := Load(dir)
		if err == nil || !strings.Contains(err.Error(), "is TOML, and Jidoka now reads YAML") {
			t.Fatalf("Load() err = %v, want TOML error", err)
		}
	})
}

func TestTriggerOnMergeAndAutomationPipelineKeys(t *testing.T) {
	t.Run("accepts pipeline key in trigger, on_merge, and automation front matter", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"pipelines/deploy.yaml": `description: Deploy target.
inputs:
  environment:
    description: Target env
steps:
  - name: deploy
    run: echo deploy
`,
			"pipelines/notify.yaml": `description: Notify target.
steps:
  - name: notify
    run: echo notify
`,
			"pipelines/default.yaml": `description: Default pipeline using pipeline key.
on_merge:
  - pipeline: deploy
    vars:
      environment: staging
  - pipeline: notify
steps:
  - name: build
    run: echo build
  - name: trigger-deploy
    trigger:
      pipeline: deploy
      vars:
        environment: prod
`,
			"automations/nightly.md": `---
schedule: "0 6 * * *"
timezone: UTC
repo: owner/repo
pipeline: default
---
Run nightly pipeline.
`,
		})
		loaded, err := Load(dir)
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		def := loaded.Pipelines["default"]
		if len(def.OnMerge) != 2 || def.OnMerge[0].Pipeline != "deploy" || def.OnMerge[1].Pipeline != "notify" {
			t.Fatalf("OnMerge = %+v", def.OnMerge)
		}
		if got := def.Steps[1].Trigger; got == nil || got.Pipeline != "deploy" || got.Vars["environment"] != "prod" {
			t.Fatalf("Trigger = %+v", got)
		}
		if len(loaded.Automations) != 1 || loaded.Automations[0].Pipeline != "default" {
			t.Fatalf("Automations = %+v", loaded.Automations)
		}
	})
}

func TestShippedExposesTheStarterPipeline(t *testing.T) {
	if _, err := fs.Stat(Shipped(), "pipelines/default.yaml"); err != nil {
		t.Fatalf("Shipped() missing pipelines/default.yaml: %v", err)
	}
}
