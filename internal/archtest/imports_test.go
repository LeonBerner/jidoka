package archtest

import (
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
)

const module = "github.com/LeonBerner/jidoka/"

// runnerSide runs steps. It must work from the wire contract alone, so a
// runner never needs the control plane's code.
var runnerSide = []string{
	"internal/runner/...",
	"internal/agentrunner/...",
	"internal/dockerrunner/...",
	"internal/kuberunner/...",
	"internal/harness/...",
	"internal/sandbox/...",
	"internal/forgeauth/...",
}

// adapters reach one outside system each.
var adapters = []string{
	"internal/forge/github/...",
	"internal/forge/forgejo/...",
}

// rules is the dependency rule from docs/adr/0001-modular-monolith.md, in the
// packages that exist today. Later issues in #67 add rules as modules appear.
var rules = []rule{
	{
		from:    []string{"internal/protocol", "internal/forge"},
		mustNot: []string{"internal/..."},
		why:     "the wire contract and the Forge port depend on nothing else in Jidoka",
	},
	{
		from:    adapters,
		mustNot: []string{"internal/sources/...", "internal/tickets/...", "internal/engine/...", "internal/controlplane/...", "internal/factory/..."},
		why:     "an adapter implements a port and never reaches into application code",
	},
	{
		from:    runnerSide,
		mustNot: []string{"internal/controlplane/...", "internal/engine/...", "internal/tickets/...", "internal/sources/..."},
		why:     "runners share only the wire contract with the control plane",
	},
	{
		from:    []string{"internal/controlplane/...", "internal/engine/...", "internal/factory/..."},
		mustNot: []string{"internal/runner/..."},
		why:     "the control plane shares only the wire contract with runners",
	},
	{
		from:    []string{"internal/tickets/..."},
		mustNot: []string{"internal/engine/...", "internal/controlplane/...", "internal/sources/..."},
		why:     "storage persists decisions and never makes them",
	},
	{
		from:    []string{"internal/engine/...", "internal/sources/..."},
		mustNot: []string{"internal/controlplane/..."},
		why:     "the domain does not depend on its transport",
	},
	{
		from:    []string{"internal/..."},
		except:  []string{"internal/cli/..."},
		mustNot: []string{"internal/cli/..."},
		why:     "only cmd/jidoka wires the commands together",
	},
}

// allowed lists the imports that break a rule today, each with the #67 issue
// that removes it. Delete an entry when its import is gone; the test says when.
var allowed = map[string]string{
	"internal/controlplane -> internal/runner":   "A3 (#71)",
	"internal/engine -> internal/runner":         "A3 (#71)",
	"internal/factory -> internal/runner":        "A3 (#71)",
	"internal/forge/forgejo -> internal/sources": "A9 (#77)",
}

func TestImportsFollowTheDependencyRule(t *testing.T) {
	for _, problem := range check(importGraph(t), rules, allowed) {
		t.Error(problem)
	}
}

// importGraph lists each package's direct imports from inside this module,
// with paths relative to the module root. Test files are left out: a test may
// reach across layers to set up what it checks.
func importGraph(t *testing.T) map[string][]string {
	t.Helper()
	command := exec.Command("go", "list", "-json=ImportPath,Imports", module+"...")
	command.Dir = "../.."
	output, err := command.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			t.Fatalf("go list: %v\n%s", err, exitErr.Stderr)
		}
		t.Fatalf("go list: %v", err)
	}
	graph := map[string][]string{}
	decoder := json.NewDecoder(strings.NewReader(string(output)))
	for {
		var listed struct {
			ImportPath string
			Imports    []string
		}
		if err := decoder.Decode(&listed); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("read go list output: %v", err)
		}
		path := strings.TrimPrefix(listed.ImportPath, module)
		graph[path] = nil
		for _, imported := range listed.Imports {
			if local, ok := strings.CutPrefix(imported, module); ok {
				graph[path] = append(graph[path], local)
			}
		}
	}
	if len(graph) < 10 {
		t.Fatalf("go list found %d packages, which means it did not list the module", len(graph))
	}
	return graph
}
