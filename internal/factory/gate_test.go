package factory

import (
	"strings"
	"testing"
	"time"
)

func TestGateParsingOverridesAndValidation(t *testing.T) {
	t.Run("short form, full form, and extends overrides", func(t *testing.T) {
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
	})

	t.Run("validation errors", func(t *testing.T) {
		for _, tc := range []struct {
			name, yaml, want string
		}{
			{
				name: "gate combined with run",
				yaml: "description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    run: true\n    gate: Go?\n  - name: c\n    run: true\n",
				want: "gate cannot be combined with agent or run",
			},
			{
				name: "gate combined with agent",
				yaml: "description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    agent: work\n    gate: Go?\n  - name: c\n    run: true\n",
				want: "gate cannot be combined with agent or run",
			},
			{
				name: "empty message scalar",
				yaml: "description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate: \"   \"\n  - name: c\n    run: true\n",
				want: "gate message is required",
			},
			{
				name: "missing message in mapping",
				yaml: "description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate:\n      timeout: 1h\n  - name: c\n    run: true\n",
				want: "gate message is required",
			},
			{
				name: "oversize message",
				yaml: "description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate: \"" + strings.Repeat("a", MaxGateMessageBytes+1) + "\"\n  - name: c\n    run: true\n",
				want: "at most 1024 bytes",
			},
			{
				name: "unknown key inside gate mapping",
				yaml: "description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate:\n      message: Go?\n      messge: typo\n  - name: c\n    run: true\n",
				want: "unknown key gate.messge",
			},
			{
				name: "invalid gate timeout",
				yaml: "description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate:\n      message: Go?\n      timeout: -5m\n  - name: c\n    run: true\n",
				want: "positive duration",
			},
			{
				name: "step-level timeout on gate",
				yaml: "description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate: Go?\n    timeout: 24h\n  - name: c\n    run: true\n",
				want: "put timeout inside gate:",
			},
			{
				name: "details path traversal",
				yaml: "description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate:\n      message: Go?\n      details: ../foo\n  - name: c\n    run: true\n",
				want: "invalid gate details filename",
			},
			{
				name: "details with slash",
				yaml: "description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate:\n      message: Go?\n      details: sub/spec.md\n  - name: c\n    run: true\n",
				want: "invalid gate details filename",
			},
			{
				name: "details leading dot",
				yaml: "description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate:\n      message: Go?\n      details: .hidden\n  - name: c\n    run: true\n",
				want: "invalid gate details filename",
			},
			{
				name: "gate as first step",
				yaml: "description: Bad.\nsteps:\n  - name: approve\n    gate: Go?\n  - name: finish\n    run: true\n",
				want: "gate cannot be the first step",
			},
			{
				name: "gate as last step",
				yaml: "description: Bad.\nsteps:\n  - name: checkout\n    run: true\n  - name: approve\n    gate: Go?\n",
				want: "gate cannot be the last step",
			},
			{
				name: "gate before checkout",
				yaml: "description: Bad.\nsteps:\n  - name: prep\n    run: true\n  - name: approve\n    gate: Go?\n  - name: checkout\n    run: true\n  - name: finish\n    run: true\n",
				want: "gate must appear after checkout",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				files := map[string]string{
					"agents/work.md":         "---\nharness: claude\n---\nWork.\n",
					"pipelines/default.yaml": tc.yaml,
				}
				if _, err := Load(writeFiles(t, files)); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("Load() err = %v, want %q", err, tc.want)
				}
			})
		}
	})
}
