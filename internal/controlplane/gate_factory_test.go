package controlplane

import (
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
)

func TestStepsFitInATokenSkipsGates(t *testing.T) {
	preset := factory.Preset{
		Name:    "deploy",
		Timeout: 2 * time.Hour,
		Steps: []runnerv1.Step{
			{Name: "checkout", Run: "checkout.sh", TimeoutMillis: (10 * time.Minute).Milliseconds()},
			{Name: "deploy-staging", Run: "deploy.sh staging", TimeoutMillis: (30 * time.Minute).Milliseconds()},
			{
				Name: "approve-prod",
				Gate: &runnerv1.Gate{
					Message:       "Promote to production?",
					TimeoutMillis: (72 * time.Hour).Milliseconds(),
					Details:       "smoke.md",
				},
			},
			{Name: "deploy-prod", Run: "deploy.sh prod", TimeoutMillis: (30 * time.Minute).Milliseconds()},
		},
	}
	if err := stepsFitInAToken("deploy", preset, 2*time.Hour); err != nil {
		t.Fatalf("stepsFitInAToken rejected preset with 72h gate: %v", err)
	}

	// Non-gate step without its own timeout still fails when run timeout > 1h.
	preset.Steps[3].TimeoutMillis = 0
	if err := stepsFitInAToken("deploy", preset, 2*time.Hour); err == nil {
		t.Fatal("expected stepsFitInAToken to reject non-gate step exceeding 1h token lifetime")
	}
}

func TestPresetsEqualComparesGateValues(t *testing.T) {
	makePreset := func(gate *runnerv1.Gate) factory.Preset {
		return factory.Preset{
			Name:        "deploy",
			Description: "Deploy.",
			Steps: []runnerv1.Step{
				{Name: "checkout", Run: "checkout.sh"},
				{Name: "approve", Gate: gate},
				{Name: "finish", Run: "finish.sh"},
			},
		}
	}

	a := makePreset(&runnerv1.Gate{Message: "Promote?", TimeoutMillis: (24 * time.Hour).Milliseconds(), Details: "smoke.md"})
	b := makePreset(&runnerv1.Gate{Message: "Promote?", TimeoutMillis: (24 * time.Hour).Milliseconds(), Details: "smoke.md"})
	if !presetsEqual(a, b) {
		t.Fatal("distinct *runnerv1.Gate pointers with equal values should compare equal")
	}

	c := makePreset(&runnerv1.Gate{Message: "Promote now?", TimeoutMillis: (24 * time.Hour).Milliseconds(), Details: "smoke.md"})
	if presetsEqual(a, c) {
		t.Fatal("presetsEqual failed to detect gate message change")
	}

	d := makePreset(&runnerv1.Gate{Message: "Promote?", TimeoutMillis: (12 * time.Hour).Milliseconds(), Details: "smoke.md"})
	if presetsEqual(a, d) {
		t.Fatal("presetsEqual failed to detect gate timeout change")
	}

	e := makePreset(&runnerv1.Gate{Message: "Promote?", TimeoutMillis: (24 * time.Hour).Milliseconds(), Details: "other.md"})
	if presetsEqual(a, e) {
		t.Fatal("presetsEqual failed to detect gate details change")
	}

	f := makePreset(nil)
	if presetsEqual(a, f) {
		t.Fatal("presetsEqual failed to detect gate vs nil gate difference")
	}
}

func TestListPipelinesIncludesGateOnStep(t *testing.T) {
	loaded := &factory.Factory{
		Presets: map[string]factory.Preset{
			"deploy": {
				Name:        "deploy",
				Description: "Deploy with gate.",
				Steps: []runnerv1.Step{
					{Name: "checkout", Run: "checkout.sh"},
					{
						Name: "approve-prod",
						Gate: &runnerv1.Gate{
							Message:       "Promote to production?",
							TimeoutMillis: (24 * time.Hour).Milliseconds(),
							Details:       "smoke.md",
						},
					},
					{Name: "deploy-prod", Run: "deploy.sh prod"},
				},
			},
		},
	}

	pipelines := pipelineMessages(loaded)
	if len(pipelines) != 1 || len(pipelines[0].Steps) != 3 {
		t.Fatalf("pipelines = %v", pipelines)
	}
	gateStep := pipelines[0].Steps[1]
	if gateStep.Name != "approve-prod" || gateStep.Run != "" || gateStep.Gate == nil {
		t.Fatalf("gateStep = %v", gateStep)
	}
	if gateStep.Gate.Message != "Promote to production?" || gateStep.Gate.Timeout.AsDuration() != 24*time.Hour || gateStep.Gate.Details != "smoke.md" {
		t.Fatalf("gateStep.Gate = %v", gateStep.Gate)
	}
}
