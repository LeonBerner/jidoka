package archtest

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// A rule limits what the packages from matches, minus those except matches,
// may import from this module. With mustNot set, it forbids what mustNot
// matches. Without it, it allows only what mayOnly matches, so an empty mayOnly
// allows nothing. A pattern names one package, or a package and everything
// below it when it ends in "/...". Paths are relative to the module root.
type rule struct {
	from    []string
	except  []string
	mustNot []string
	mayOnly []string
	why     string
}

func (r rule) forbids(path string) bool {
	if r.mustNot != nil {
		return matchesAny(r.mustNot, path)
	}
	return !matchesAny(r.mayOnly, path)
}

func (r rule) covers(path string) bool {
	return matchesAny(r.from, path) && !matchesAny(r.except, path)
}

func matches(pattern, path string) bool {
	if base, ok := strings.CutSuffix(pattern, "/..."); ok {
		return path == base || strings.HasPrefix(path, base+"/")
	}
	return path == pattern
}

func matchesAny(patterns []string, path string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool { return matches(pattern, path) })
}

func check(graph map[string][]string, rules []rule) []string {
	var problems []string
	packages := make([]string, 0, len(graph))
	for path := range graph {
		packages = append(packages, path)
	}
	sort.Strings(packages)
	for _, from := range packages {
		for _, to := range graph[from] {
			for _, r := range rules {
				if r.covers(from) && r.forbids(to) {
					problems = append(problems, fmt.Sprintf("%s imports %s, which the dependency rule forbids: %s", from, to, r.why))
					break
				}
			}
		}
	}
	return problems
}

func checkTestPackages(graph map[string][]string) []string {
	var problems []string
	for from, imports := range graph {
		for _, to := range imports {
			if strings.HasSuffix(to, "test") && !strings.HasSuffix(from, "test") {
				problems = append(problems, fmt.Sprintf("%s imports %s, which only tests and packages named *test may do: a test package lets through what production code must refuse", from, to))
			}
		}
	}
	sort.Strings(problems)
	return problems
}

// With from set, a libraryRule limits only those packages. Without it, it limits all but only.
type libraryRule struct {
	from      []string
	libraries []string
	only      []string
	why       string
}

func checkLibraries(libraries map[string][]string, rule libraryRule) []string {
	var problems []string
	packages := make([]string, 0, len(libraries))
	for path := range libraries {
		packages = append(packages, path)
	}
	sort.Strings(packages)
	for _, from := range packages {
		if matchesAny(rule.only, from) || rule.from != nil && !matchesAny(rule.from, from) {
			continue
		}
		for _, to := range libraries[from] {
			if slices.ContainsFunc(rule.libraries, func(library string) bool { return strings.HasPrefix(to, library) }) {
				problems = append(problems, fmt.Sprintf("%s imports %s, which the dependency rule forbids: %s", from, to, rule.why))
			}
		}
	}
	return problems
}
