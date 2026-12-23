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
