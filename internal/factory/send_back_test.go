package factory

import (
	"strings"
	"testing"
)

const sendBackBase = `description: Build, check, ask.
steps:
  - name: checkout
    run: checkout.sh
  - name: plan
    agent: work
  - name: implement
    agent: work
  - name: check
    run: check.sh
  - name: approve
    gate:
      message: Ship it?
%s  - name: publish
    run: publish.sh
`

func loadSendBack(t *testing.T, files map[string]string) (*Factory, error) {
	t.Helper()
	files["agents/work.md"] = "---\nharness: claude\n---\nDo the work.\n"
	return loadAlone(writeFiles(t, files))
}

func TestAGateGoesBackToItsStepOrTheLastAgent(t *testing.T) {
	pipeline := func(gate string) string { return strings.Replace(sendBackBase, "%s", gate, 1) }
	loaded, err := loadSendBack(t, map[string]string{
		"pipelines/default.yaml": pipeline(""),
		"pipelines/named.yaml":   pipeline("      send_back_to: plan\n"),
		"pipelines/child.yaml":   "extends: named\nsteps:\n  - name: approve\n    gate:\n      send_back_to: check\n",
		"pipelines/kept.yaml":    "extends: named\nsteps:\n  - name: approve\n    gate:\n      timeout: 1h\n",
		"pipelines/cleared.yaml": "extends: named\nsteps:\n  - name: approve\n    gate:\n      send_back_to: null\n",
		"pipelines/started.yaml": "extends: default\nsteps:\n  - name: start\n    after: implement\n    trigger: other\n",
		"pipelines/other.yaml":   "description: No agent.\nsteps:\n  - name: checkout\n    run: checkout.sh\n  - name: approve\n    gate: Go?\n  - name: go\n    run: go.sh\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"default": "implement", "named": "plan", "child": "check", "kept": "plan", "cleared": "implement", "started": "", "other": ""} {
		if got := loaded.Pipelines[name].SendBackTo["approve"]; got != want {
			t.Errorf("%s: the gate sends back to %q, want %q", name, got, want)
		}
	}
}

func TestAGateRefusesAStepThatCannotTakeTheJobBack(t *testing.T) {
	for target, want := range map[string]string{
		"publish":  `send_back_to "publish" is not a step before the gate`,
		"nothing":  `send_back_to "nothing" is not a step before the gate`,
		"checkout": `send_back_to "checkout" must come after checkout and the first step`,
		"ask":      `send_back_to "ask" must be a step that runs a command or an agent`,
		"plan":     `send_back_to "plan" would run trigger step start again and start its jobs twice`,
		"[plan]":   "gate send_back_to must be a step name",
	} {
		child := "extends: default\nsteps:\n" +
			"  - name: start\n    after: plan\n    trigger: other\n" +
			"  - name: ask\n    before: check\n    gate: Check it?\n" +
			"  - name: approve\n    gate:\n      send_back_to: " + target + "\n"
		_, err := loadSendBack(t, map[string]string{
			"pipelines/default.yaml": strings.Replace(sendBackBase, "%s", "", 1),
			"pipelines/child.yaml":   child,
			"pipelines/other.yaml":   "description: Other.\nsteps:\n  - name: go\n    run: go.sh\n",
		})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("send_back_to %s: err = %v, want %q", target, err, want)
		}
	}
}
