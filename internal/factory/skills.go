package factory

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// A Skill is what the front matter of a SKILL.md says: the name a harness
// installs the skill by, which is its folder's, and when to read it.
type Skill struct {
	Name        string
	Description string
}

// ParseSkill reads the front matter of a SKILL.md. It needs a name and a
// description, which it returns on one line, and leaves any other key to the
// harness.
func ParseSkill(body string) (Skill, error) {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	end := -1
	if lines[0] == "---" {
		end = slices.Index(lines[1:], "---")
	}
	if end < 0 {
		return Skill{}, errors.New("has no front matter: open it with a --- line, then name and description, then a --- line")
	}
	var front struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end+1], "\n")), &front); err != nil {
		return Skill{}, fmt.Errorf("front matter: %w", err)
	}
	skill := Skill{Name: strings.TrimSpace(front.Name), Description: strings.Join(strings.Fields(front.Description), " ")}
	switch {
	case skill.Name == "":
		return Skill{}, errors.New("front matter has no name: give it the name of the skill's folder")
	case skill.Description == "":
		return Skill{}, errors.New("front matter has no description: say what the skill does and when to use it")
	}
	return skill, nil
}

var (
	// link matches an inline Markdown link or image and captures its target,
	// without an optional quoted title.
	link = regexp.MustCompile(`\[[^\]]*\]\(\s*([^)\s]+)(?:\s+"[^"]*")?\s*\)`)
	// codeSpan matches inline code, where a link is only text.
	codeSpan = regexp.MustCompile("``.*?``|`[^`]*`")
	// scheme matches a target that is a URL, not a path.
	scheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
)

// CheckSkills reports what stops the skills among files, bodies by path, from
// working. Only paths in skills/ count, and each folder there is a skill. A
// skill needs a SKILL.md that ParseSkill reads, named after its folder. A
// relative link in a Markdown file must lead to a file, or a folder above
// one, in skills/: a run carries only that folder, and a harness installs
// only it. Each problem names its skill, or its file when it is in none.
func CheckSkills(files map[string]string) []error {
	var paths []string
	inside := map[string]bool{".": true}
	folders := map[string]bool{}
	for name := range files {
		relative, ok := strings.CutPrefix(name, skillsKind.directory+"/")
		if !ok {
			continue
		}
		paths = append(paths, relative)
		for directory := relative; directory != "."; directory = path.Dir(directory) {
			inside[directory] = true
		}
		if folder, _, nested := strings.Cut(relative, "/"); nested {
			folders[folder] = true
		}
	}
	var problems []error
	for _, folder := range slices.Sorted(maps.Keys(folders)) {
		body, ok := files[skillsKind.directory+"/"+folder+"/SKILL.md"]
		if !ok {
			problems = append(problems, fmt.Errorf("skill %s: has no SKILL.md", folder))
			continue
		}
		skill, err := ParseSkill(body)
		switch {
		case err != nil:
			problems = append(problems, fmt.Errorf("skill %s: SKILL.md: %w", folder, err))
		case skill.Name != folder:
			problems = append(problems, fmt.Errorf("skill %s: SKILL.md names the skill %q: a harness installs a skill by its folder, so make them match", folder, skill.Name))
		}
	}
	slices.Sort(paths)
	for _, relative := range paths {
		if path.Ext(relative) == ".md" {
			problems = append(problems, checkLinks(relative, files[skillsKind.directory+"/"+relative], inside)...)
		}
	}
	return problems
}

// checkLinks reports each relative link in a Markdown file, at relative in
// skills/, that leads to nothing inside, or out of skills/. Links in code are
// only text, so they are left alone.
func checkLinks(relative, body string, inside map[string]bool) []error {
	var problems []error
	fenced := false
	for i, line := range strings.Split(body, "\n") {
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
			resolved := path.Join(path.Dir(relative), target)
			switch {
			case strings.HasPrefix(target, "/") || resolved == ".." || strings.HasPrefix(resolved, "../"):
				problems = append(problems, fmt.Errorf("%s:%d links to %s, outside %s/: link only to files in it", where(relative), i+1, match[1], skillsKind.directory))
			case !inside[resolved]:
				problems = append(problems, fmt.Errorf("%s:%d links to %s, which is not in %s/: fix the link or add the file", where(relative), i+1, match[1], skillsKind.directory))
			}
		}
	}
	return problems
}

// where names a file in skills/ by its skill and its path in the skill's
// folder, or by its own path when it is in no skill.
func where(relative string) string {
	if folder, file, nested := strings.Cut(relative, "/"); nested {
		return "skill " + folder + ": " + file
	}
	return skillsKind.directory + "/" + relative
}
