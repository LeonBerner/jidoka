package factory

import (
	"testing"

	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func TestAFileTakesEachOptionByItsName(t *testing.T) {
	for i, option := range new(contract.AgentOptions).EachOption() {
		value := "high"
		if option.Name == "harness" {
			value = "claude"
		}
		line := option.Name + ": " + value + "\n"
		loaded, err := FromSources(map[string]string{
			"agents/work.md":         "---\nharness: claude\n---\nWork.\n",
			"pipelines/default.yaml": "description: Work.\n" + line + "steps:\n  - name: work\n    agent: work\n",
			"pipelines/step.yaml":    "description: Work.\nsteps:\n  - name: work\n    agent: work\n    " + line,
			"automations/tidy.md":    "---\nrepo: owner/repo\npipeline: default\n" + line + "---\nTidy.\n",
		})
		if err != nil {
			t.Fatalf("%s: %v", option.Name, err)
		}
		pipeline, step := loaded.Pipelines["default"], loaded.Pipelines["step"].Steps[0]
		for place, options := range map[string]contract.AgentOptions{"pipeline": pipeline.AgentOptions, "step": step.AgentOptions, "automation": loaded.Automations[0].AgentOptions} {
			if got := *options.EachOption()[i].Value; got != value {
				t.Errorf("a %s loses the %s: %+v", place, option.Name, options)
			}
		}
	}
}
