// Package archtest holds Jidoka's architecture rules as tests: the dependency
// rule, which docs/adr/0001-modular-monolith.md explains, and the vocabulary
// rule, which keeps the old names for a job and a pipeline out of the repository.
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

// check returns what is wrong with graph, a package's direct imports by path:
// each import a rule forbids that allowed does not list, and each allowed entry
// that no longer happens, so the allowlist only ever shrinks. allowed is keyed
// "from -> to", and its value names the issue that removes the import.
func check(graph map[string][]string, rules []rule, allowed map[string]string) []string {
	var problems []string
	seen := map[string]bool{}
	packages := make([]string, 0, len(graph))
	for path := range graph {
		packages = append(packages, path)
	}
	sort.Strings(packages)
	for _, from := range packages {
		for _, to := range graph[from] {
			for _, r := range rules {
				if !r.covers(from) || !r.forbids(to) {
					continue
				}
				key := from + " -> " + to
				if _, ok := allowed[key]; ok {
					seen[key] = true
				} else {
					problems = append(problems, fmt.Sprintf("%s imports %s, which the dependency rule forbids: %s", from, to, r.why))
				}
				break
			}
		}
	}
	stale := make([]string, 0, len(allowed))
	for key, issue := range allowed {
		if !seen[key] {
			stale = append(stale, fmt.Sprintf("%s no longer happens (%s fixed it): delete it from allowed", key, issue))
		}
	}
	sort.Strings(stale)
	return append(problems, stale...)
}
