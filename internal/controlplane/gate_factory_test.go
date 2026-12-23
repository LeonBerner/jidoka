package controlplane

import (
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
)

func TestStepsFitInATokenSkipsGates(t *testing.T) {
	pipeline := factory.Pipeline{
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
	if err := stepsFitInAToken("deploy", pipeline, 2*time.Hour); err != nil {
		t.Fatalf("stepsFitInAToken rejected pipeline with 72h gate: %v", err)
	}

	pipeline.Steps[3].TimeoutMillis = 0
	if err := stepsFitInAToken("deploy", pipeline, 2*time.Hour); err == nil {
		t.Fatal("expected stepsFitInAToken to reject non-gate step exceeding 1h token lifetime")
	}
}

func TestListPipelinesIncludesGateOnStep(t *testing.T) {
	loaded := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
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

func TestStepsFitInATokenSkipsTriggers(t *testing.T) {
	pipeline := factory.Pipeline{
		Name:    "release",
		Timeout: 2 * time.Hour,
		Steps: []runnerv1.Step{
			{Name: "build", Run: "build.sh", TimeoutMillis: (30 * time.Minute).Milliseconds()},
			{Name: "trigger-deploy", Trigger: &runnerv1.Trigger{Pipeline: "deploy", Vars: map[string]string{"environment": "staging"}}},
		},
	}
	if err := stepsFitInAToken("release", pipeline, 2*time.Hour); err != nil {
		t.Fatalf("stepsFitInAToken rejected pipeline with trigger step: %v", err)
	}
}
