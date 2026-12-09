package archtest

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// skillsRoot is the folder that holds our own skills. People install it on its
// own, as a plugin for their harness, so nothing in it may lean on Jidoka or on
// a file outside it.
const skillsRoot = "skills"

// jidokaOnly are the strings that tie a skill to Jidoka: its environment
// variables and its factory.
var jidokaOnly = []string{"JIDOKA_", "factory/"}

var (
	// link matches an inline Markdown link or image and captures its target,
	// without an optional quoted title.
	link = regexp.MustCompile(`\[[^\]]*\]\(\s*([^)\s]+)(?:\s+"[^"]*")?\s*\)`)
	// codeSpan matches inline code, where a link is only text.
	codeSpan = regexp.MustCompile("``.*?``|`[^`]*`")
	// scheme matches a target that is a URL, not a path.
	scheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
)

// checkSkills reports what stops a skill under skills/ from working on its own
// in any harness: a mention of Jidoka, a SKILL.md whose front matter a harness
// cannot install it by, and a link that leads nowhere once the folder is
// installed.
func checkSkills(files map[string][]byte) []string {
	inside := map[string]bool{}
	for name := range files {
		if strings.HasPrefix(name, skillsRoot+"/") {
			for dir := name; dir != "."; dir = path.Dir(dir) {
				inside[dir] = true
			}
		}
	}
	var problems []string
	for _, name := range sortedKeys(files) {
		if !strings.HasPrefix(name, skillsRoot+"/") || skipped(name) || isBinary(files[name]) {
			continue
		}
		content := string(files[name])
		problems = append(problems, checkPortable(name, content)...)
		if path.Base(name) == "SKILL.md" {
			problems = append(problems, checkFrontMatter(name, content)...)
		}
		if strings.HasSuffix(name, ".md") {
			problems = append(problems, checkLinks(name, content, inside)...)
		}
	}
	return problems
}

// checkPortable reports each line of a skill file that mentions Jidoka.
func checkPortable(name, content string) []string {
	var problems []string
	for i, line := range strings.Split(content, "\n") {
		for _, word := range jidokaOnly {
			if strings.Contains(line, word) {
				problems = append(problems, fmt.Sprintf("%s:%d mentions %s: a skill must work in any harness, so put Jidoka's own rules in the factory overlay", name, i+1, word))
			}
		}
	}
	return problems
}

// checkFrontMatter reports a SKILL.md that does not open with front matter
// holding a name and a description, or whose name is not its folder's.
// Harnesses install a skill by its folder.
func checkFrontMatter(name, content string) []string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	end := -1
	if lines[0] == "---" {
		end = slices.Index(lines[1:], "---")
	}
	if end < 0 {
		return []string{fmt.Sprintf("%s has no front matter: open it with a --- line, then name and description, then a --- line", name)}
	}
	var fields struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end+1], "\n")), &fields); err != nil {
		return []string{fmt.Sprintf("%s has front matter that is not valid YAML, so a harness cannot read it: %v", name, err)}
	}
	folder := path.Base(path.Dir(name))
	var problems []string
	switch {
	case strings.TrimSpace(fields.Name) == "":
		problems = append(problems, fmt.Sprintf("%s has no name in its front matter: set it to %q, the name of its folder", name, folder))
	case fields.Name != folder:
		problems = append(problems, fmt.Sprintf("%s is named %q but sits in the folder %q: harnesses install a skill by its folder, so make them match", name, fields.Name, folder))
	}
	if strings.TrimSpace(fields.Description) == "" {
		problems = append(problems, fmt.Sprintf("%s has no description in its front matter: say what the skill does and when to use it", name))
	}
	return problems
}

// checkLinks reports each relative link in a Markdown file under skills/ that
// leads to no tracked file or folder, or out of skills/. inside holds every
// tracked file under skills/ and every folder above one. Links in code are
// only text, so they are left alone.
func checkLinks(name, content string, inside map[string]bool) []string {
	var problems []string
	fenced := false
	for i, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		for _, match := range link.FindAllStringSubmatch(codeSpan.ReplaceAllString(line, ""), -1) {
			target, _, _ := strings.Cut(match[1], "#")
			if target == "" || scheme.MatchString(target) {
				continue
			}
			resolved := path.Join(path.Dir(name), target)
			if strings.HasPrefix(target, "/") {
				resolved = path.Clean(target)
			}
			switch {
			case resolved != skillsRoot && !strings.HasPrefix(resolved, skillsRoot+"/"):
				problems = append(problems, fmt.Sprintf("%s:%d links to %s, outside %s/: the folder is installed on its own, so link only to files inside it", name, i+1, match[1], skillsRoot))
			case !inside[resolved]:
				problems = append(problems, fmt.Sprintf("%s:%d links to %s, which git does not track: fix the link or add the file", name, i+1, match[1]))
			}
		}
	}
	return problems
}
