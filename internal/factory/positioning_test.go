package factory

import (
	"strings"
	"testing"
	"time"
)

func TestExtendsBeforeAfterStepPositioning(t *testing.T) {
	files := map[string]string{
		"agents/spec.md": "---\nharness: claude\n---\nWrite a spec.\n",
		"pipelines/base.yaml": `description: Base pipeline.
steps:
  - name: checkout
    run: checkout.sh
  - name: implement
    run: implement.sh
  - name: test
    run: test.sh
`,
		"pipelines/feature.yaml": `description: Feature pipeline with before placement.
extends: base
steps:
  - name: spec
    before: implement
    agent: spec
  - name: approve-spec
    before: implement
    gate:
      message: Build this spec?
      details: spec.md
      timeout: 72h
`,
		"pipelines/after-order.yaml": `description: Multiple after steps preserve declaration order.
extends: base
steps:
  - name: lint
    after: checkout
    run: lint.sh
  - name: audit
    after: checkout
    run: audit.sh
  - name: pre-test
    before: test
    run: pre-test.sh
  - name: extra-after-checkout
    after: checkout
    run: extra.sh
`,
		"pipelines/grandchild.yaml": `description: Targets a step added by the merged parent pipeline.
extends: feature
steps:
  - name: review-spec
    after: spec
    run: review-spec.sh
`,
	}

	loaded, err := loadAlone(writeFiles(t, files))
	if err != nil {
		t.Fatalf("Load() err = %v", err)
	}

	stepNames := func(p Pipeline) []string {
		out := make([]string, len(p.Steps))
		for i, s := range p.Steps {
			out[i] = s.Name
		}
		return out
	}

	feature := loaded.Pipelines["feature"]
	if got := strings.Join(stepNames(feature), ","); got != "checkout,spec,approve-spec,implement,test" {
		t.Fatalf("feature steps = %q, want checkout,spec,approve-spec,implement,test", got)
	}
	gateStep := feature.Steps[2]
	if gateStep.Gate == nil || gateStep.Gate.Message != "Build this spec?" || gateStep.Gate.Details != "spec.md" || gateStep.Gate.TimeoutMillis != (72*time.Hour).Milliseconds() || gateStep.Run != "" {
		t.Fatalf("gateStep = %+v", gateStep)
	}

	afterOrder := loaded.Pipelines["after-order"]
	if got := strings.Join(stepNames(afterOrder), ","); got != "checkout,lint,audit,extra-after-checkout,implement,pre-test,test" {
		t.Fatalf("after-order steps = %q, want checkout,lint,audit,extra-after-checkout,implement,pre-test,test", got)
	}

	grandchild := loaded.Pipelines["grandchild"]
	if got := strings.Join(stepNames(grandchild), ","); got != "checkout,spec,review-spec,approve-spec,implement,test" {
		t.Fatalf("grandchild steps = %q, want checkout,spec,review-spec,approve-spec,implement,test", got)
	}
}

func TestExtendsBeforeAfterValidationErrors(t *testing.T) {
	base := "description: Base.\nsteps:\n  - name: checkout\n    run: checkout.sh\n  - name: implement\n    run: implement.sh\n"

	for _, tc := range []struct {
		name, child, want string
		noExtends         bool
	}{
		{
			name: "before and after mutually exclusive",
			child: `extends: base
steps:
  - name: extra
    before: implement
    after: checkout
    run: extra.sh
`,
			want: "before or after, not both",
		},
		{
			name:      "before on non-extending pipeline",
			noExtends: true,
			child: `description: Standalone.
steps:
  - name: a
    run: true
  - name: b
    before: a
    run: true
`,
			want: "only allowed in pipelines using extends",
		},
		{
			name:      "after on non-extending pipeline",
			noExtends: true,
			child: `description: Standalone.
steps:
  - name: a
    run: true
  - name: b
    after: a
    run: true
`,
			want: "only allowed in pipelines using extends",
		},
		{
			name: "before on overridden step",
			child: `extends: base
steps:
  - name: implement
    before: checkout
    run: new.sh
`,
			want: "cannot be used when overriding an existing step",
		},
		{
			name: "after on overridden step",
			child: `extends: base
steps:
  - name: checkout
    after: implement
    run: new.sh
`,
			want: "cannot be used when overriding an existing step",
		},
		{
			name: "before unknown target",
			child: `extends: base
steps:
  - name: extra
    before: nonexistent
    run: extra.sh
`,
			want: `before references unknown step "nonexistent"`,
		},
		{
			name: "after unknown target",
			child: `extends: base
steps:
  - name: extra
    after: nonexistent
    run: extra.sh
`,
			want: `after references unknown step "nonexistent"`,
		},
		{
			name: "before sibling new step not in merged base",
			child: `extends: base
steps:
  - name: first
    after: checkout
    run: first.sh
  - name: second
    after: first
    run: second.sh
`,
			want: `after references unknown step "first"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"pipelines/base.yaml": base}
			if tc.noExtends {
				files = map[string]string{"pipelines/default.yaml": tc.child}
			} else {
				files["pipelines/child.yaml"] = tc.child
			}
			if _, err := loadAlone(writeFiles(t, files)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load() err = %v, want %q", err, tc.want)
			}
		})
	}
}
