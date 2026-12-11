package factory

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const coreSkill = "---\nname: core\ndescription: >-\n  Read first.\n  Then the rest.\n---\n" +
	"Pick a [playbook](playbooks/bug-fix.md), [part](playbooks/bug-fix.md#steps \"Steps\") or [all of them](playbooks/).\n" +
	"See [the review skill](../review/SKILL.md), [the web](https://example.com/x.md) and [here](#top).\n" +
	"Code is text: `[x](nowhere.md)`\n" +
	"```\n[x](nowhere.md)\n```\n"

// withSkills is a valid factory with two skills that link to each other.
func withSkills() map[string]string {
	files := validFactory()
	files["skills/core/SKILL.md"] = coreSkill
	files["skills/core/playbooks/bug-fix.md"] = "# Bug fix\n\nGo [back](../SKILL.md).\n"
	files["skills/review/SKILL.md"] = "---\r\nname: review\r\ndescription: Review a change.\r\nallowed-tools: Read\r\n---"
	return files
}

func TestLoadCarriesEachSkillIntoEveryRun(t *testing.T) {
	files := withSkills()
	loaded, err := Load(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"skills/core/SKILL.md", "skills/core/playbooks/bug-fix.md", "skills/review/SKILL.md"} {
		if loaded.Files[path] != files[path] {
			t.Errorf("files[%s] = %q, want %q", path, loaded.Files[path], files[path])
		}
	}
	rebuilt, err := FromSources(loaded.Sources)
	if err != nil || rebuilt.Files["skills/core/playbooks/bug-fix.md"] != files["skills/core/playbooks/bug-fix.md"] {
		t.Fatalf("rebuilt files = %v, err = %v", rebuilt, err)
	}
}

func TestLoadLeavesOutFilesBesideTheSkillFolders(t *testing.T) {
	files := withSkills()
	files["skills/README.md"] = "# Our skills\n"
	loaded, err := Load(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := loaded.Sources["skills/README.md"]; ok {
		t.Fatal("the factory read a file that is in no skill")
	}
	if _, err := FromSources(files); err == nil || !strings.Contains(err.Error(), "skills/README.md: not a factory file") {
		t.Fatalf("a snapshot with a file in no skill: err = %v", err)
	}
}

func TestLoadRefusesASymlinkInASkill(t *testing.T) {
	root := writeFiles(t, withSkills())
	if err := os.Symlink("/etc/hosts", filepath.Join(root, "skills", "core", "playbooks", "hosts.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("error = %v", err)
	}
}

func TestABrokenSkillStopsTheFactoryAndIsNamed(t *testing.T) {
	for _, test := range []struct {
		name, want string
		change     func(map[string]string)
	}{
		{"no SKILL.md", "skill core: has no SKILL.md", func(files map[string]string) {
			delete(files, "skills/core/SKILL.md")
		}},
		{"no front matter", "skill core: SKILL.md: has no front matter", func(files map[string]string) {
			files["skills/core/SKILL.md"] = "# Core\n"
		}},
		{"front matter not closed", "skill core: SKILL.md: has no front matter", func(files map[string]string) {
			files["skills/core/SKILL.md"] = "---\nname: core\ndescription: Read first.\n"
		}},
		{"front matter not YAML", "skill core: SKILL.md: front matter:", func(files map[string]string) {
			files["skills/core/SKILL.md"] = "---\nname: core\ndescription: use when: a colon is not quoted\n---\n"
		}},
		{"no name", "skill core: SKILL.md: front matter has no name", func(files map[string]string) {
			files["skills/core/SKILL.md"] = "---\ndescription: Read first.\n---\n"
		}},
		{"no description", "skill core: SKILL.md: front matter has no description", func(files map[string]string) {
			files["skills/core/SKILL.md"] = "---\nname: core\ndescription: \"  \"\n---\n"
		}},
		{"another folder's name", `skill core: SKILL.md names the skill "router"`, func(files map[string]string) {
			files["skills/core/SKILL.md"] = "---\nname: router\ndescription: Read first.\n---\n"
		}},
		{"broken link", "skill core: playbooks/bug-fix.md:3 links to ../nope.md, which is not in skills/", func(files map[string]string) {
			files["skills/core/playbooks/bug-fix.md"] = "# Bug fix\n\nGo [back](../nope.md).\n"
		}},
		{"link out of skills", "skill core: playbooks/bug-fix.md:1 links to ../../../prompts/rules.md, outside skills/", func(files map[string]string) {
			files["skills/core/playbooks/bug-fix.md"] = "[rules](../../../prompts/rules.md)\n"
		}},
		{"absolute link", "skill review: SKILL.md:5 links to /skills/core/SKILL.md, outside skills/", func(files map[string]string) {
			files["skills/review/SKILL.md"] = "---\nname: review\ndescription: Review a change.\n---\n[core](/skills/core/SKILL.md)\n"
		}},
		{"hidden file", "skills/core/.env: invalid file name", func(files map[string]string) {
			files["skills/core/.env"] = "x"
		}},
		{"too big", "agents, prompts, scripts, skills and project overlays must add up to less than 4 MiB", func(files map[string]string) {
			for _, name := range []string{"a", "b", "c", "d", "e"} {
				files["skills/core/references/"+name+".md"] = strings.Repeat("x", 1<<20-1)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := withSkills()
			test.change(files)
			if _, err := Load(writeFiles(t, files)); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("Load: error = %v, want %q", err, test.want)
			}
			if _, err := FromSources(files); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("FromSources: error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestCheckSkillsReportsEveryProblem(t *testing.T) {
	files := withSkills()
	files["skills/core/SKILL.md"] = "---\nname: core\n---\n[gone](gone.md)\n"
	files["skills/review/SKILL.md"] = "---\nname: other\ndescription: Review.\n---\n"
	var problems []string
	for _, err := range CheckSkills(files) {
		problems = append(problems, err.Error())
	}
	want := []string{
		"skill core: SKILL.md: front matter has no description: say what the skill does and when to use it",
		`skill review: SKILL.md names the skill "other": a harness installs a skill by its folder, so make them match`,
		"skill core: SKILL.md:4 links to gone.md, which is not in skills/: fix the link or add the file",
	}
	if strings.Join(problems, "\n") != strings.Join(want, "\n") {
		t.Fatalf("problems =\n%s\nwant\n%s", strings.Join(problems, "\n"), strings.Join(want, "\n"))
	}
}

func TestParseSkillReadsItsNameAndDescription(t *testing.T) {
	skill, err := ParseSkill(coreSkill)
	if err != nil || skill != (Skill{Name: "core", Description: "Read first. Then the rest."}) {
		t.Fatalf("skill = %+v, err = %v", skill, err)
	}
	skill, err = ParseSkill(withSkills()["skills/review/SKILL.md"])
	if err != nil || skill != (Skill{Name: "review", Description: "Review a change."}) {
		t.Fatalf("a skill with CRLF lines, a harness's own key and no body: skill = %+v, err = %v", skill, err)
	}
}

func TestShippedHoldsEachSkillFolderAndNothingBesideIt(t *testing.T) {
	for _, path := range []string{"pipelines/default.yaml", "skills/core/SKILL.md", "skills/core/playbooks/bug-fix.md", "skills/core/references/principles/fix-root-causes.md"} {
		if _, err := fs.Stat(Shipped(), path); err != nil {
			t.Errorf("Shipped() has no %s: %v", path, err)
		}
	}
	for _, path := range []string{"skills/README.md", "skills/embed.go", "skills/.claude-plugin/plugin.json"} {
		if _, err := fs.Stat(Shipped(), path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Shipped() has %s, which is in no skill: %v", path, err)
		}
	}
}

func TestUpgradeInstallsTheSkillsAndKeepsATeamsEdits(t *testing.T) {
	directory := t.TempDir()
	if _, err := Upgrade(directory, false); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(directory)
	if err != nil {
		t.Fatalf("the shipped factory does not load: %v", err)
	}
	if loaded.Files["skills/core/SKILL.md"] == "" || len(loaded.Updates) != 0 {
		t.Fatalf("files = %v, updates = %v", slices.Sorted(maps.Keys(loaded.Files)), loaded.Updates)
	}
	manifest, _, err := LoadManifest(directory)
	if err != nil || manifest.Files["skills/core/SKILL.md"] == "" {
		t.Fatalf("the manifest has no hash for the core skill: %v, err = %v", manifest.Files, err)
	}

	edited := "---\nname: core\ndescription: Our own router.\n---\nWork our way.\n"
	if err := os.WriteFile(filepath.Join(directory, "skills", "core", "SKILL.md"), []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(directory, "skills", "core", "references")); err != nil {
		t.Fatal(err)
	}
	result, err := Upgrade(directory, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range result.Entries {
		if entry.Action != ActionCreated || !strings.HasPrefix(entry.Path, "skills/core/references/") {
			t.Errorf("upgrade did %s to %s", entry.Action, entry.Path)
		}
	}
	if body, _ := os.ReadFile(filepath.Join(directory, "skills", "core", "SKILL.md")); string(body) != edited || len(result.Entries) == 0 {
		t.Fatalf("SKILL.md = %q after %d changes", body, len(result.Entries))
	}
	if _, err := Load(directory); err != nil {
		t.Fatalf("the upgraded factory does not load: %v", err)
	}
}
