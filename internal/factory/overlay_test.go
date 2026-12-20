package factory

import (
	"maps"
	"strings"
	"testing"
)

func skillFile(name, description string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\n---\nWork carefully.\n"
}

// withOverlays is a valid factory with a shared prompt and skill. It has a
// project on GitHub that overlays both and adds its own, and a project on
// another forge that adds a prompt.
func withOverlays() map[string]string {
	files := validFactory()
	files["prompts/rules.md"] = "Shared rules.\n"
	files["skills/core/SKILL.md"] = skillFile("core", "Shared core.") + "See [the playbook](playbooks/fix.md).\n"
	files["skills/core/playbooks/fix.md"] = "Fix it.\n"
	files["projects/owner/app/prompts/rules.md"] = "App rules.\n"
	files["projects/owner/app/prompts/release.md"] = "Release the app.\n"
	files["projects/owner/app/skills/core/SKILL.md"] = skillFile("core", "The app's core.")
	files["projects/owner/app/skills/deploy/SKILL.md"] = skillFile("deploy", "Deploy the app.")
	files["projects/codeberg.org/owner/site/prompts/rules.md"] = "Site rules.\n"
	return files
}

func TestAProjectOverlayAppendsPromptsAndReplacesSkills(t *testing.T) {
	files := withOverlays()
	loaded, err := Load(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"prompts/plan.md":        files["prompts/plan.md"],
		"prompts/rules.md":       "Shared rules.\n\nApp rules.\n",
		"prompts/release.md":     "Release the app.\n",
		"scripts/agent.sh":       files["scripts/agent.sh"],
		"skills/core/SKILL.md":   skillFile("core", "The app's core."),
		"skills/deploy/SKILL.md": skillFile("deploy", "Deploy the app."),
	}
	rebuilt, err := FromSources(loaded.Sources)
	if err != nil {
		t.Fatal(err)
	}
	for _, factory := range []*Factory{loaded, rebuilt} {
		for _, repo := range []string{"owner/app", "OWNER/App"} {
			if got := factory.FilesFor(repo); !maps.Equal(got, want) {
				t.Errorf("files for %s = %v\nwant %v", repo, got, want)
			}
		}
		if got := factory.FilesFor("codeberg.org/owner/site")["prompts/rules.md"]; got != "Shared rules.\n\nSite rules.\n" {
			t.Errorf("rules for the site = %q", got)
		}
		shared := map[string]string{}
		for _, path := range []string{"prompts/plan.md", "prompts/rules.md", "scripts/agent.sh", "skills/core/SKILL.md", "skills/core/playbooks/fix.md"} {
			shared[path] = files[path]
		}
		if got := factory.FilesFor("owner/other"); !maps.Equal(got, shared) {
			t.Errorf("files for a project with no overlay = %v\nwant %v", got, shared)
		}
	}
}

func TestAMalformedOverlayStopsTheFactory(t *testing.T) {
	for _, test := range []struct {
		path, want string
	}{
		{"projects/owner/rules.md", "is not a project overlay file"},
		{"projects/owner/app/rules.md", "is not a project overlay file"},
		{"projects/owner/app/scripts/deploy.sh", "is not a project overlay file"},
		{"projects/owner/app/prompts/team/rules.md", "is not a project overlay file"},
		{"projects/owner/app/skills/README.md", "is not a project overlay file"},
		{"projects/owner/app/prompts/.rules.md", "is not a project overlay file"},
		{"projects/owner/a_b!/prompts/rules.md", `"owner/a_b!" is not a repository like owner/name`},
		{"projects/github.com/owner/app/prompts/rules.md", "the repository github.com/owner/app is stored as owner/app, so its overlay goes in projects/owner/app/"},
	} {
		t.Run(test.path, func(t *testing.T) {
			files := validFactory()
			files[test.path] = "Rules.\n"
			if _, err := Load(writeFiles(t, files)); err == nil || !strings.Contains(err.Error(), test.path+": "+test.want) {
				t.Errorf("load: err = %v, want %q", err, test.want)
			}
			if _, err := FromSources(files); err == nil || !strings.Contains(err.Error(), test.path+": "+test.want) {
				t.Errorf("from sources: err = %v, want %q", err, test.want)
			}
		})
	}
}

func TestABrokenOverlaySkillStopsTheFactoryAndNamesItsProject(t *testing.T) {
	for _, test := range []struct {
		name, want string
		change     func(map[string]string)
	}{
		{"misnamed", "project owner/app: skill core: SKILL.md names the skill \"other\"", func(files map[string]string) {
			files["projects/owner/app/skills/core/SKILL.md"] = skillFile("other", "Misnamed.")
		}},
		{"link to a replaced file", "project owner/app: skill review: SKILL.md:6 links to ../core/playbooks/fix.md, which is not in skills/", func(files map[string]string) {
			files["skills/review/SKILL.md"] = skillFile("review", "Review.") + "Fix with [the playbook](../core/playbooks/fix.md).\n"
		}},
		{"one repository twice", "projects/OWNER/app and projects/owner/app overlay one repository", func(files map[string]string) {
			files["projects/OWNER/app/prompts/rules.md"] = "More rules.\n"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := withOverlays()
			test.change(files)
			if _, err := FromSources(files); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want %q", err, test.want)
			}
		})
	}
}

func TestOverlaysCountTowardTheSizeLimit(t *testing.T) {
	files := validFactory()
	for _, project := range []string{"a", "b", "c", "d", "e"} {
		files["projects/owner/"+project+"/prompts/rules.md"] = strings.Repeat("x", maxFileBytes-1)
	}
	if _, err := FromSources(files); err == nil || !strings.Contains(err.Error(), "must add up to less than") {
		t.Fatalf("err = %v", err)
	}
}
