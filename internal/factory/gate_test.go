package factory

import (
	"testing"
	"time"
)

func TestGateParsingAndOverrides(t *testing.T) {
	files := map[string]string{
		"pipelines/deploy.yaml": `description: Deploy with approval gates.
harness: claude
model: sonnet
steps:
  - name: checkout
    run: checkout.sh
  - name: deploy-staging
    run: deploy.sh staging
  - name: approve-short
    gate: Promote to staging check?
  - name: smoke
    run: smoke.sh
  - name: approve-prod
    gate:
      message: "  Promote to production?  "
      timeout: 24h
      details: smoke-test.md
  - name: deploy-prod
    run: deploy.sh prod
`,
		"pipelines/deploy-fast.yaml": `extends: deploy
steps:
  - name: approve-prod
    gate:
      timeout: 2h
`,
		"pipelines/deploy-custom.yaml": `extends: deploy
steps:
  - name: approve-prod
    gate: Ship production release?
`,
		"pipelines/deploy-clear.yaml": `extends: deploy
steps:
  - name: approve-prod
    gate:
      timeout: null
      details: ""
`,
		"pipelines/no-checkout.yaml": `description: Gate without checkout step.
steps:
  - name: prepare
    run: prepare.sh
  - name: approve
    gate: Continue?
  - name: finish
    run: finish.sh
`,
	}
	loaded, err := Load(writeFiles(t, files))
	if err != nil {
		t.Fatalf("Load() err = %v", err)
	}

	deploy := loaded.Pipelines["deploy"]
	shortGate := deploy.Steps[2]
	if shortGate.Gate == nil || shortGate.Gate.Message != "Promote to staging check?" || shortGate.Gate.TimeoutMillis != 0 || shortGate.Gate.Details != "" {
		t.Fatalf("shortGate = %+v", shortGate)
	}
	if shortGate.Harness != "" || shortGate.Model != "" {
		t.Fatalf("gate step should not inherit pipeline harness/model: %+v", shortGate)
	}
	fullGate := deploy.Steps[4]
	if fullGate.Gate == nil || fullGate.Gate.Message != "Promote to production?" || fullGate.Gate.TimeoutMillis != (24*time.Hour).Milliseconds() || fullGate.Gate.Details != "smoke-test.md" {
		t.Fatalf("fullGate = %+v", fullGate)
	}
	// WithOverride must preserve gate steps without attaching harness/model.
	overridden := deploy.WithOverride("codex", "gpt-5")
	if overridden.Steps[4].Gate == nil || overridden.Steps[4].Harness != "" || overridden.Steps[4].Model != "" {
		t.Fatalf("overridden gate step = %+v", overridden.Steps[4])
	}

	// Override only timeout preserves message and details.
	fastGate := loaded.Pipelines["deploy-fast"].Steps[4].Gate
	if fastGate == nil || fastGate.Message != "Promote to production?" || fastGate.TimeoutMillis != (2*time.Hour).Milliseconds() || fastGate.Details != "smoke-test.md" {
		t.Fatalf("fastGate = %+v", fastGate)
	}

	// Short-form override updates message while preserving timeout and details.
	customGate := loaded.Pipelines["deploy-custom"].Steps[4].Gate
	if customGate == nil || customGate.Message != "Ship production release?" || customGate.TimeoutMillis != (24*time.Hour).Milliseconds() || customGate.Details != "smoke-test.md" {
		t.Fatalf("customGate = %+v", customGate)
	}

	// Null timeout and empty details clear inherited fields.
	clearGate := loaded.Pipelines["deploy-clear"].Steps[4].Gate
	if clearGate == nil || clearGate.Message != "Promote to production?" || clearGate.TimeoutMillis != 0 || clearGate.Details != "" {
		t.Fatalf("clearGate = %+v", clearGate)
	}

	// Gate without checkout is valid when not first or last.
	if g := loaded.Pipelines["no-checkout"].Steps[1].Gate; g == nil || g.Message != "Continue?" {
		t.Fatalf("no-checkout gate = %+v", g)
	}
}
