package factory

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/harness"
)

// Needs lists the harnesses a pipeline's agents run, sorted, so the control
// plane sends its jobs only to a runner that has them. An agent of a native
// harness that names its own program is left out: a runner cannot tell
// whether it has that program. An acp agent's harness, acp:<program>, names
// the program a runner lists under acp:.
func (f *Factory) Needs(pipeline Pipeline) []string {
	seen := map[string]bool{}
	for _, step := range pipeline.Steps {
		for _, agent := range f.stepResolvedAgents(pipeline.EffectiveStep(step)) {
			if _, acp := harness.ACPProgram(agent.Harness); acp || agent.Program == "" {
				seen[agent.Harness] = true
			}
		}
	}
	needs := make([]string, 0, len(seen))
	for name := range seen {
		needs = append(needs, name)
	}
	sort.Strings(needs)
	return needs
}

var agentCall = regexp.MustCompile(`jidoka\s+agent\s+([A-Za-z0-9][A-Za-z0-9_-]*)`)

type StepScript struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// StepScripts returns the files from factory/scripts/ named by step.Run, in
// order of first appearance, ignoring shell comments.
func (f *Factory) StepScripts(step runnerv1.Step) []StepScript {
	text := withoutComments(step.Run)
	var scripts []StepScript
	seen := map[string]bool{}
	for _, word := range strings.Fields(text) {
		path := "scripts/" + strings.TrimPrefix(word, "./")
		if seen[path] {
			continue
		}
		if content, ok := f.Files[path]; ok {
			seen[path] = true
			scripts = append(scripts, StepScript{Path: path, Content: content})
		}
	}
	return scripts
}

// StepAgents names the agents a step runs, in order, with any override
// applied, so a job can show them before it starts. It reads the
// step's command and any script from scripts/ that the command names for
// "jidoka agent <name>", leaving out shell comments. A step that runs no
// agent, or one Jidoka cannot see into, has none.
func (f *Factory) StepAgents(step runnerv1.Step) []runnerv1.Agent {
	resolved := f.stepResolvedAgents(step)
	agents := make([]runnerv1.Agent, 0, len(resolved))
	for _, agent := range resolved {
		agents = append(agents, runnerv1.Agent{Name: agent.Name, Harness: agent.Harness, Model: agent.Model, Effort: agent.Effort, Advisor: agent.Advisor})
	}
	return agents
}

// checkAgents reports each agent of the pipeline whose harness does not take
// the options its step's override leaves it with.
func (f *Factory) checkAgents(pipeline Pipeline) error {
	var problems []error
	for _, step := range pipeline.Steps {
		step = pipeline.EffectiveStep(step)
		for _, agent := range f.stepFileAgents(step) {
			if _, err := agent.Override(stepOverride(step)); err != nil {
				problems = append(problems, fmt.Errorf("step %s: agent %s: %w", step.Name, agent.Name, err))
			}
		}
	}
	return errors.Join(problems...)
}

func (f *Factory) stepResolvedAgents(step runnerv1.Step) []harness.Agent {
	agents := f.stepFileAgents(step)
	for i, agent := range agents {
		if overridden, err := agent.Override(stepOverride(step)); err == nil {
			agents[i] = overridden
		}
	}
	return agents
}

// stepFileAgents are the agents a step runs as their files say, before its
// override.
func (f *Factory) stepFileAgents(step runnerv1.Step) []harness.Agent {
	text := withoutComments(step.Run)
	for _, word := range strings.Fields(text) {
		if script, ok := f.Files["scripts/"+strings.TrimPrefix(word, "./")]; ok {
			text += "\n" + withoutComments(script)
		}
	}
	agents := []harness.Agent{}
	for _, match := range agentCall.FindAllStringSubmatch(text, -1) {
		if agent, ok := f.Agents[match[1]]; ok {
			agents = append(agents, agent)
		}
	}
	return agents
}

// withoutComments drops shell comments from a script: a # that starts a word,
// outside quotes, to the end of its line.
func withoutComments(script string) string {
	var out strings.Builder
	var quote rune
	escaped, comment, wordStart := false, false, true
	for _, char := range script {
		separator := false
		switch {
		case comment:
			if char != '\n' {
				continue
			}
			comment, separator = false, true
		case escaped:
			escaped = false
		case quote != 0:
			if char == quote {
				quote = 0
			} else if char == '\\' && quote == '"' {
				escaped = true
			}
		case char == '\\':
			escaped = true
		case char == '\'' || char == '"':
			quote = char
		case char == '#' && wordStart:
			comment = true
			continue
		default:
			separator = strings.ContainsRune(" \t\n;&|()", char)
		}
		wordStart = separator
		out.WriteRune(char)
	}
	return out.String()
}
