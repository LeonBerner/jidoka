package factory

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func TestSavedAutomationsCreateListUpdateAndDelete(t *testing.T) {
	store, _ := openStore(t, nil)
	ctx := t.Context()

	list, err := store.Automations(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("empty list = %v, %v", list, err)
	}

	created, err := store.CreateAutomation(ctx, Automation{
		Name:         "triage-prs",
		Repo:         "owner/app",
		Pipeline:     "default",
		Prompt:       "Review open pull requests.",
		Schedule:     "0 9 * * 1-5",
		Timezone:     "UTC",
		AgentOptions: contract.AgentOptions{Harness: "codex", Model: "gpt-5-codex", Effort: "ultra"},
		RunsOn:       []string{" GPU ", "linux", "gpu"},
		Vars:         map[string]string{"environment": "staging", "notes": ""},
		CreatedBy:    "alice",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.Name != "triage-prs" || created.Harness != "codex" || created.Model != "gpt-5-codex" || created.Effort != "ultra" || created.Schedule != "0 9 * * 1-5" || !slices.Equal(created.RunsOn, []string{"gpu", "linux"}) || !maps.Equal(created.Vars, map[string]string{"environment": "staging", "notes": ""}) {
		t.Fatalf("created = %+v", created)
	}

	if _, err := store.CreateAutomation(ctx, Automation{Name: "triage-prs", Repo: "owner/app", Pipeline: "default", Prompt: "Dup"}); !errors.Is(err, ErrAutomationExists) {
		t.Fatalf("duplicate err = %v, want ErrAutomationExists", err)
	}

	if _, err := store.CreateAutomation(ctx, Automation{
		Name:     "audit-deps",
		Repo:     "owner/api",
		Pipeline: "neon",
		Prompt:   "Audit dependencies.",
	}); err != nil {
		t.Fatalf("create manual: %v", err)
	}

	list, err = store.Automations(ctx)
	if err != nil || len(list) != 2 || list[0].Name != "audit-deps" || list[1].Name != "triage-prs" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list[0].Schedule != "" || list[0].Timezone != "" || len(list[0].RunsOn) != 0 {
		t.Fatalf("manual automation should have empty schedule and runs_on: %+v", list[0])
	}
	if !slices.Equal(list[1].RunsOn, []string{"gpu", "linux"}) {
		t.Fatalf("listed runs_on = %v, want [gpu linux]", list[1].RunsOn)
	}

	updated, err := store.UpdateAutomation(ctx, Automation{
		Name:         "triage-prs",
		Repo:         "owner/api",
		Pipeline:     "opus",
		Prompt:       "Updated prompt.",
		AgentOptions: contract.AgentOptions{Harness: "claude", Model: "opus", Effort: "low", Advisor: "fable"},
		RunsOn:       []string{"MacOS", "arm64"},
		Vars:         map[string]string{"environment": "prod"},
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Repo != "owner/api" || updated.Pipeline != "opus" || updated.Schedule != "" || updated.Harness != "claude" || updated.Model != "opus" || updated.Effort != "low" || updated.Advisor != "fable" || !slices.Equal(updated.RunsOn, []string{"arm64", "macos"}) || !maps.Equal(updated.Vars, map[string]string{"environment": "prod"}) {
		t.Fatalf("updated = %+v", updated)
	}
	fetched, err := store.Automation(ctx, "triage-prs")
	if err != nil || !slices.Equal(fetched.RunsOn, []string{"arm64", "macos"}) || !maps.Equal(fetched.Vars, map[string]string{"environment": "prod"}) {
		t.Fatalf("fetched automation = %+v, %v", fetched, err)
	}

	if _, err := store.UpdateAutomation(ctx, Automation{Name: "missing", Repo: "owner/app", Pipeline: "default", Prompt: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing update err = %v", err)
	}

	removed, err := store.DeleteAutomation(ctx, "triage-prs")
	if err != nil || !removed {
		t.Fatalf("delete = %v, %v", removed, err)
	}
	removed, err = store.DeleteAutomation(ctx, "triage-prs")
	if err != nil || removed {
		t.Fatalf("second delete = %v, %v", removed, err)
	}
}

func TestADamagedColumnOfOptionsFailsTheRead(t *testing.T) {
	store, db := openStore(t, nil)
	for _, name := range []string{"damaged", "whole"} {
		if _, err := store.CreateAutomation(t.Context(), Automation{Name: name, Repo: "owner/app", Pipeline: "default", Prompt: "Audit.", AgentOptions: contract.AgentOptions{Effort: "high"}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := databasetest.SQL(db).ExecContext(t.Context(), `UPDATE automations SET agent_options = '{"effort":' WHERE name = 'damaged'`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Automation(t.Context(), "damaged"); err == nil || !strings.Contains(err.Error(), "decode the agent options") {
		t.Errorf("the damaged automation: err = %v", err)
	}
	if list, err := store.Automations(t.Context()); err == nil {
		t.Errorf("the list = %+v, want the error of the damaged row", list)
	}
	if whole, err := store.Automation(t.Context(), "whole"); err != nil || whole.Effort != "high" {
		t.Errorf("the whole automation = %+v, err = %v", whole, err)
	}
}
