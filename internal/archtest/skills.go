package archtest

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/LeonBerner/jidoka/internal/factory"
)

const skillsRoot = "skills"

var jidokaOnly = []string{"JIDOKA_", "factory/"}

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

func isBinary(content []byte) bool {
	return bytes.IndexByte(content[:min(len(content), 8000)], 0) >= 0
}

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
