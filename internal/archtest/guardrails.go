package archtest

import (
	"bufio"
	"bytes"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// maxLines is the most lines a Go file someone writes by hand may have. A larger
// file costs an agent more to read than any one change needs.
const maxLines = 1000

var generated = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.$`)

// checkFileSizes reports each Go file that is not a test and not generated and
// has more than maxLines lines, unless oversized lists it. oversized holds the
// line count each listed file has, so a listed file must not grow, and when it
// shrinks or goes the entry must shrink or go too.
func checkFileSizes(files map[string][]byte, oversized map[string]int) []string {
	var problems []string
	for _, name := range sortedKeys(files) {
		content := files[name]
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || skipped(name) || generated.Match(content) {
			continue
		}
		lines := bytes.Count(content, []byte("\n"))
		allowed, listed := oversized[name]
		switch {
		case !listed && lines > maxLines:
			problems = append(problems, fmt.Sprintf("%s has %d lines, more than %d: split it by concept", name, lines, maxLines))
		case listed && lines > allowed:
			problems = append(problems, fmt.Sprintf("%s grew from %d to %d lines; it is listed as too long, so it may only shrink", name, allowed, lines))
		case listed && lines <= maxLines:
			problems = append(problems, fmt.Sprintf("%s has %d lines now; take it off the list of files that are too long", name, lines))
		case listed && lines < allowed:
			problems = append(problems, fmt.Sprintf("%s shrank to %d lines; lower its entry in the list of files that are too long from %d to %d", name, lines, allowed, lines))
		}
	}
	for _, name := range sortedKeys(oversized) {
		if _, ok := files[name]; !ok {
			problems = append(problems, fmt.Sprintf("%s is listed as too long but does not exist; take it off the list", name))
		}
	}
	return problems
}

// guideSections are the headings every module's AGENTS.md has, in this order.
var guideSections = []string{"## Owns", "## Invariants", "## Tests"}

// moduleOf is the module a file belongs to: a folder directly under internal/
// or cmd/, or api. It is false for a file outside every module.
func moduleOf(name string) (string, bool) {
	segments := strings.Split(name, "/")
	switch {
	case segments[0] == "api" && len(segments) > 1:
		return "api", true
	case (segments[0] == "internal" || segments[0] == "cmd") && len(segments) > 2:
		return segments[0] + "/" + segments[1], true
	}
	return "", false
}

func checkModuleGuides(files map[string][]byte) []string {
	modules := map[string]bool{}
	for name := range files {
		if module, ok := moduleOf(name); ok && strings.HasSuffix(name, ".go") && !skipped(name) {
			modules[module] = true
		}
	}
	var problems []string
	for _, module := range sortedKeys(modules) {
		guide, ok := files[module+"/AGENTS.md"]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s has no AGENTS.md: say what it owns, its invariants and how to test it", module))
			continue
		}
		var headings []string
		for line := range strings.Lines(string(guide)) {
			if line = strings.TrimSpace(line); slices.Contains(guideSections, line) {
				headings = append(headings, line)
			}
		}
		if !slices.Equal(headings, guideSections) {
			problems = append(problems, fmt.Sprintf("%s/AGENTS.md has the sections %q; it needs %q, in that order", module, headings, guideSections))
		}
	}
	return problems
}

// tiers are the test tiers docs/development.md describes.
var tiers = []string{"unit", "contract", "e2e"}

// checkTestTiers reports each package with tests that the tier list leaves out
// or names twice. It also reports each line that names an unknown tier or a
// folder with no tests. A package is the folder of its test files.
func checkTestTiers(files map[string][]byte, list []byte) []string {
	tested := map[string]bool{}
	for name := range files {
		if strings.HasSuffix(name, "_test.go") && !skipped(name) {
			tested[path.Dir(name)] = true
		}
	}
	var problems []string
	seen := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(list))
	for number := 1; scanner.Scan(); number++ {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			problems = append(problems, fmt.Sprintf("line %d: want \"<tier> <package folder>\", got %q", number, line))
			continue
		}
		tier, pkg := fields[0], fields[1]
		switch {
		case !slices.Contains(tiers, tier):
			problems = append(problems, fmt.Sprintf("line %d: %s is not a tier; use one of %q", number, tier, tiers))
		case !tested[pkg]:
			problems = append(problems, fmt.Sprintf("line %d: %s has no tests; take it off the list", number, pkg))
		case seen[pkg] != "":
			problems = append(problems, fmt.Sprintf("line %d: %s is in the %s tier already", number, pkg, seen[pkg]))
		}
		seen[pkg] = tier
	}
	for _, pkg := range sortedKeys(tested) {
		if seen[pkg] == "" {
			problems = append(problems, fmt.Sprintf("%s has tests but no tier; add it to scripts/test-tiers.txt", pkg))
		}
	}
	return problems
}

// readsDocs matches a test that opens a doc of the repository. The test can name a path
// into docs/ or a Markdown file at the root, such as ARCHITECTURE.md. It can also join
// "docs" to the root. A bare "docs" is no read: a pipeline or step may be called that.
var readsDocs = regexp.MustCompile(`"(\.\./)+(docs/|[A-Z][A-Z_-]*\.md")|Join\([^)]*"docs"`)

// checkDocsTests reports each package whose tests read the docs but which list does not
// name, and each listed package that has no tests. CI runs only the listed packages for a
// pull request that changes only docs, so an unlisted one would stop checking them.
func checkDocsTests(files map[string][]byte, list []byte) []string {
	tested, reading := map[string]bool{}, map[string]bool{}
	for name, content := range files {
		if !strings.HasSuffix(name, "_test.go") || skipped(name) {
			continue
		}
		tested[path.Dir(name)] = true
		if readsDocs.Match(content) {
			reading[path.Dir(name)] = true
		}
	}
	var problems []string
	listed := map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(list))
	for number := 1; scanner.Scan(); number++ {
		pkg := strings.TrimSpace(scanner.Text())
		if pkg == "" || strings.HasPrefix(pkg, "#") {
			continue
		}
		if !tested[pkg] {
			problems = append(problems, fmt.Sprintf("line %d: %s has no tests; take it off the list", number, pkg))
		}
		listed[pkg] = true
	}
	for _, pkg := range sortedKeys(reading) {
		if !listed[pkg] {
			problems = append(problems, fmt.Sprintf("%s has tests that read the docs; add it to scripts/docs-tests.txt", pkg))
		}
	}
	return problems
}

// instructionFile matches the names that coding agents load as instructions.
// Some file systems ignore case, so a doc must not take one in another case.
var instructionFile = regexp.MustCompile(`(?i)^(agents|claude)\.md$`)

func checkDocNames(files map[string][]byte) []string {
	var problems []string
	for _, file := range sortedKeys(files) {
		if name := path.Base(file); instructionFile.MatchString(name) && name != "AGENTS.md" && name != "CLAUDE.md" {
			problems = append(problems, fmt.Sprintf("%s is named like an agent's instruction file: agents load it as instructions where case does not count. Rename it", file))
		}
	}
	return problems
}

func skipped(file string) bool {
	segments := strings.Split(file, "/")
	for i, segment := range segments {
		switch {
		case segment == ".git", segment == "node_modules", segment == "dist":
			return true
		case segment == "src" && i+1 < len(segments) && segments[i+1] == "gen":
			return true
		}
	}
	return false
}

var opensPostgres = regexp.MustCompile(`\bdatabasetest\.(Open|RequirePostgres|PostgresDSN)\(`)

// checkPostgresTests reports each package whose tests can run on PostgreSQL, but which no
// step of the workflow with TEST_POSTGRES_URL runs. skip gives the reason for a package that
// stays out.
func checkPostgresTests(files map[string][]byte, workflow []byte, skip map[string]string) ([]string, error) {
	var ci struct {
		Jobs map[string]struct {
			Steps []struct {
				Env map[string]string `yaml:"env"`
				Run string            `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(workflow, &ci); err != nil {
		return nil, err
	}
	var patterns []string
	for _, job := range ci.Jobs {
		for _, step := range job.Steps {
			if step.Env["TEST_POSTGRES_URL"] == "" {
				continue
			}
			for _, word := range strings.Fields(step.Run) {
				if pattern, ok := strings.CutPrefix(word, "./"); ok {
					patterns = append(patterns, pattern)
				}
			}
		}
	}
	runs := func(pkg string) bool {
		return slices.ContainsFunc(patterns, func(pattern string) bool {
			folder, below := strings.CutSuffix(pattern, "/...")
			return pkg == folder || below && strings.HasPrefix(pkg, folder+"/")
		})
	}
	missing := map[string]bool{}
	for name, content := range files {
		pkg := path.Dir(name)
		if strings.HasSuffix(name, "_test.go") && !skipped(name) && opensPostgres.Match(content) && skip[pkg] == "" && !runs(pkg) {
			missing[pkg] = true
		}
	}
	var problems []string
	for _, pkg := range sortedKeys(missing) {
		problems = append(problems, fmt.Sprintf("%s has tests for PostgreSQL that CI never runs there; add it to the PostgreSQL job in .github/workflows/ci.yml", pkg))
	}
	return problems, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
