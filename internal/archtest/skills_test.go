package archtest

import (
	"slices"
	"strings"
	"testing"
)

func TestSkillsWorkInAnyHarness(t *testing.T) {
	for _, problem := range checkSkills(trackedFiles(t)) {
		t.Error(problem)
	}
}

func TestCheckSkills(t *testing.T) {
	files := map[string][]byte{
		"skills/README.md": []byte("[a skill](good/) and [gone](missing.md) and [root](/skills/good/SKILL.md)\n"),
		"skills/good/SKILL.md": []byte(`---
name: good
description: >-
  Shows every link a skill may have.
---
[ref](references/a.md) [part](references/a.md#part "a title") ![plan](playbooks)
[here](#top) [web](https://example.com/x) [mail](mailto:a@example.com)
Code is text: ` + "`[x](nowhere.md)`" + `
` + "```" + `
[x](nowhere.md) $JIDOKA_DIR
` + "```" + `
`),
		"skills/good/references/a.md":   []byte("[back](../SKILL.md) [readme](../../README.md) [docs](../../../docs/x.md)\n"),
		"skills/good/playbooks/p.md":    []byte("# A playbook\n"),
		"skills/env/SKILL.md":           []byte("---\nname: env\ndescription: Reads the environment.\n---\nRead $JIDOKA_DIR.\nSee factory/rules.md.\n"),
		"skills/nofront/SKILL.md":       []byte("# No front matter\n"),
		"skills/unclosed/SKILL.md":      []byte("---\nname: unclosed\ndescription: Never closes.\n"),
		"skills/blank/SKILL.md":         []byte("---\nname: \"\"\n---\n"),
		"skills/renamed/SKILL.md":       []byte("---\nname: other\ndescription: Moved folders.\n---\n"),
		"skills/badyaml/SKILL.md":       []byte("---\nname: badyaml\ndescription: use when: a colon is not quoted\n---\n"),
		"skills/env/logo.png":           []byte("\x00JIDOKA_"),
		"internal/factory/AGENTS.md":    []byte("JIDOKA_DIR and factory/ and [x](nowhere.md)\n"),
		"skills/good/references/b.yaml": []byte("[x](nowhere.md)\n"),
		"skills/notes/todo.md":          []byte("# A folder with no SKILL.md\n"),
		"skills/.claude-plugin/a.json":  []byte(`{"name": "jidoka"}`),
	}
	problems := checkSkills(files)
	want := []string{
		"skills/README.md:1 links to missing.md, which is not in skills/",
		"skills/README.md:1 links to /skills/good/SKILL.md, outside skills/",
		"skill badyaml: SKILL.md: front matter:",
		"skill blank: SKILL.md: front matter has no name",
		"skills/env/SKILL.md:5 mentions JIDOKA_",
		"skills/env/SKILL.md:6 mentions factory/",
		"skills/good/SKILL.md:10 mentions JIDOKA_",
		"skill good: references/a.md:1 links to ../../../docs/x.md, outside skills/",
		"skill nofront: SKILL.md: has no front matter",
		"skill notes: has no SKILL.md",
		"skill renamed: SKILL.md names the skill \"other\"",
		"skill unclosed: SKILL.md: has no front matter",
	}
	for _, w := range want {
		if !slices.ContainsFunc(problems, func(p string) bool { return strings.HasPrefix(p, w) }) {
			t.Errorf("no problem starts with %q in %q", w, problems)
		}
	}
	if len(problems) != len(want) {
		t.Errorf("want %d problems, got %q", len(want), problems)
	}
}
