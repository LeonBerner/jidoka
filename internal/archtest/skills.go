package archtest

import (
	"fmt"
	"strings"

	"github.com/LeonBerner/jidoka/internal/factory"
)

// skillsRoot is the folder that holds our own skills. Every factory gets a copy,
// so nothing in it may lean on a file outside it. Jidoka's own rules go in the
// factory overlay.
const skillsRoot = "skills"

// jidokaOnly are the strings that tie a skill to Jidoka: its environment
// variables and its factory.
var jidokaOnly = []string{"JIDOKA_", "factory/"}

// checkSkills reports what stops a skill under skills/ from working on its own
// in any harness: a mention of Jidoka, and what factory.CheckSkills finds,
// which a factory checks too when it loads.
func checkSkills(files map[string][]byte) []string {
	var problems []string
	skills := map[string]string{}
	for _, name := range sortedKeys(files) {
		if !strings.HasPrefix(name, skillsRoot+"/") || skipped(name) {
			continue
		}
		skills[name] = string(files[name])
		if !isBinary(files[name]) {
			problems = append(problems, checkPortable(name, string(files[name]))...)
		}
	}
	for _, problem := range factory.CheckSkills(skills) {
		problems = append(problems, problem.Error())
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
