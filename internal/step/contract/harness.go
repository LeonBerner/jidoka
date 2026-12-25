package contract

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ActionPrefix starts every line that names an action the agent took. The web
// app shows the latest one as what a running job does now.
const ActionPrefix = "▸ "

type Harness struct {
	// Name is also the name of the harness's program, because runners find and probe a harness by it.
	Name            string
	Title           string
	CommandRequired bool
	// Efforts are weakest first.
	Efforts         []string
	Advisor         bool
	ModelExamples   []string
	effortFromAgent bool
}

// harnesses are the harnesses Jidoka runs, sorted by name.
var harnesses = []Harness{
	{Name: "acp", CommandRequired: true, effortFromAgent: true},
	{Name: "agy", Title: "Antigravity", ModelExamples: []string{"gemini-4-neon-high"}},
	{Name: "claude", Title: "Claude Code", ModelExamples: []string{"sonnet", "opus", "haiku"}, Efforts: []string{"low", "medium", "high", "xhigh", "max"}, Advisor: true},
	{Name: "codex", Title: "Codex", ModelExamples: []string{"gpt-5-codex", "gpt-5"}, Efforts: []string{"low", "medium", "high", "xhigh", "max", "ultra"}},
	{Name: "pi", Title: "Pi", ModelExamples: []string{"claude-sonnet-4-5"}, Efforts: []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}},
}

func lookupHarness(name string) (Harness, bool) {
	at := slices.IndexFunc(harnesses, func(each Harness) bool { return each.Name == name })
	if at < 0 {
		return Harness{}, false
	}
	return harnesses[at], true
}

func harnessOf(name string) (Harness, bool) {
	if _, acp := ACPProgram(name); acp {
		name = "acp"
	}
	return lookupHarness(name)
}

const acpPrefix = "acp:"

func ACPHarness(program string) string { return acpPrefix + program }

func ACPProgram(name string) (string, bool) { return strings.CutPrefix(name, acpPrefix) }

var programName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func ValidateRunnerHarness(name string) error {
	program, acp := ACPProgram(name)
	switch {
	case slices.Contains(HarnessNames(), name):
	case !acp:
		return fmt.Errorf("harness must be one of %s or acp:<program>, not %q", strings.Join(HarnessNames(), ", "), name)
	case !programName.MatchString(program):
		return fmt.Errorf("the program in %q must be a plain name: letters, digits and . _ -, starting with a letter or digit", name)
	}
	return nil
}

// KnownHarnesses leaves out acp, which only a factory names.
func KnownHarnesses() []Harness {
	return slices.DeleteFunc(slices.Clone(harnesses), func(each Harness) bool { return each.CommandRequired })
}

func HarnessNames() []string {
	names := make([]string, 0, len(harnesses))
	for _, each := range KnownHarnesses() {
		names = append(names, each.Name)
	}
	return names
}

func HarnessTitle(name string) string {
	if program, acp := ACPProgram(name); acp {
		return program
	}
	if known, ok := lookupHarness(name); ok && known.Title != "" {
		return known.Title
	}
	return name
}
