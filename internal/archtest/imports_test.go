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

// shared is the kernel both sides build on: the runner protocol, the Forge
// port, agent files, configuration, GitHub App tokens and merge-gate logic. It
// may import only itself.
var shared = []string{
	"api/runner/v1",
	"internal/forge",
	"internal/harness",
	"internal/config",
	"internal/githubapp",
	"internal/ship",
}

// runnerSDK is a runner's side of the runner protocol, which any runner
// written in Go may build on.
const runnerSDK = "api/runner/sdk"

// runnerSide runs steps. It shares only the kernel with the control plane.
var runnerSide = []string{
	"internal/runner/...",
	"internal/agentrunner/...",
	"internal/dockerrunner/...",
	"internal/kuberunner/...",
	"internal/e2brunner/...",
	"internal/sandbox/...",
	"internal/forgeauth/...",
	"internal/egress/...",
}

// cores are the lifecycles as pure state machines: decide(state, event) →
// (state, effects), with no I/O.
var cores = []string{
	"internal/jobs",
	"internal/runs",
}

// controlPlane decides and records. It shares only the kernel with runners.
var controlPlane = []string{
	"internal/jobs",
	"internal/runs",
	"internal/runs/store/...",
	"internal/controlplane/...",
	"internal/engine/...",
	"internal/database/...",
	"internal/identity/...",
	"internal/fleet/...",
	"internal/jobs/store/...",
	"internal/jobs/access",
	"internal/insights/...",
	"internal/orchestrator",
	"internal/sources/...",
	"internal/factory/...",
	"internal/triggers/...",
	"internal/traces/...",
	"internal/lessons/...",
}

// adapters each reach one outside system through a port.
var adapters = []string{
	"internal/forge/github/...",
	"internal/forge/forgejo/...",
}

// rules is the dependency rule from docs/adr/0001-modular-monolith.md, in the
// packages that exist today. Later issues in #67 add rules as modules appear.
// A package two rules cover is reported under the first.
var rules = []rule{
	{
		from:    []string{"api/..."},
		mayOnly: []string{"api/..."},
		why:     "the contract depends on nothing else in Jidoka",
	},
	{
		from:    []string{runnerSDK, "api/runner/conformance"},
		mayOnly: []string{"api/runner/v1"},
		why:     "a runner in Go, or a check of one, needs only the runner protocol",
	},
	{
		from:    []string{runnerSDK + "/example"},
		mayOnly: []string{"api/runner/v1", runnerSDK},
		why:     "the example runner shows what a runner outside Jidoka needs: the protocol and the SDK",
	},
	{
		from: []string{"internal/forge", "internal/tracker", "internal/metrics"},
		why:  "a port depends on nothing else in Jidoka",
	},
	{
		from:    []string{"internal/metrics/prometheus"},
		mayOnly: []string{"internal/metrics"},
		why:     "the metrics adapter implements the metrics port and knows no module",
	},
	{
		from:    []string{"internal/...", "cmd/..."},
		except:  []string{"internal/controlplane", "internal/metrics/..."},
		mustNot: []string{"internal/metrics/prometheus"},
		why:     "a module records through the metrics port, and only the control plane, which serves the metrics listener, picks the adapter",
	},
	{
		from:    shared,
		mayOnly: shared,
		why:     "the shared kernel builds only on itself",
	},
	{
		from:    adapters,
		mayOnly: append([]string{"internal/forge/...", "internal/tracker"}, shared...),
		why:     "an adapter implements a port and never reaches into application code",
	},
	{
		from:    []string{"internal/forge/labeltracker"},
		mayOnly: []string{"internal/forge", "internal/tracker"},
		why:     "the label tracker implements the Tracker port on a forge's issues, through a port of its own that each adapter fills",
	},
	{
		from:    runnerSide,
		mayOnly: append(append([]string{runnerSDK}, runnerSide...), shared...),
		why:     "runners share only the shared kernel with the control plane",
	},
	{
		from:    cores,
		mayOnly: append([]string{"api/runner/v1", "api/events/v1"}, cores...),
		why:     "a lifecycle is pure: it reads the contract and other lifecycles, and nothing that does I/O",
	},
	{
		from:    []string{"internal/database/..."},
		mayOnly: append([]string{"internal/database/..."}, shared...),
		why:     "the database is plumbing: it opens and migrates, and knows no module",
	},
	{
		from:    []string{"internal/identity/..."},
		mayOnly: append([]string{"internal/database/...", "internal/identity/..."}, shared...),
		why:     "identity owns its tables and reaches another module only through an interface it defines",
	},
	{
		from:    []string{"internal/fleet/..."},
		mayOnly: append([]string{"internal/database/...", "internal/fleet/..."}, shared...),
		why:     "fleet owns the runners table and reaches run data only through an interface it defines",
	},
	{
		from:    []string{"internal/factory/..."},
		mayOnly: append([]string{"internal/database/...", "internal/factory/...", "internal/triggers/...", "examples", "skills"}, shared...),
		why:     "the factory owns the automations, projects and factory_snapshots tables and reaches run data only through an interface it defines; examples and skills only embed the files it ships",
	},
	{
		from:    []string{"internal/runs/store/..."},
		mayOnly: append(append([]string{"internal/database/...", "internal/runs/store/..."}, shared...), "internal/runs"),
		why:     "the runs store owns the run tables and knows no job: it reads the run lifecycle, and the module that owns the jobs calls it",
	},
	{
		from:    []string{"internal/jobs/store/..."},
		mayOnly: append(append([]string{"api/events/v1", "internal/database/...", "internal/jobs/store/...", "internal/runs/store/..."}, shared...), cores...),
		why:     "the jobs store records what the lifecycles decide and never decides itself, and reaches runs through the runs store",
	},
	{
		from:    []string{"internal/jobs/access"},
		mayOnly: []string{"internal/forge", "internal/jobs"},
		why:     "the permission check asks the forge through its port and the team through an interface of its own, so every path that makes Jidoka act can use it",
	},
	{
		from:    []string{"internal/orchestrator"},
		mayOnly: []string{"internal/jobs", "internal/jobs/store"},
		why:     "the orchestrator port names the job types it passes and nothing else, so a durable engine can implement it without reaching into the modules that call it",
	},
	{
		from:    []string{"internal/insights/..."},
		mayOnly: append(append([]string{"internal/insights/...", "internal/jobs/store/...", "internal/runs/store/..."}, shared...), cores...),
		why:     "insights owns no table: it reads facts from the jobs store and the runs store and joins them itself, so it holds no SQL and never imports the database",
	},

	{
		from:    []string{"internal/lessons"},
		mayOnly: []string{"api/runner/v1", "internal/forge"},
		why:     "lessons decide what corrections teach with no I/O: they read the forge's neutral types and mask secrets by the runner protocol's rule",
	},
	{
		from:    []string{"internal/lessons/store/..."},
		mayOnly: append([]string{"internal/database/...", "internal/lessons/..."}, shared...),
		why:     "the lessons store owns its tables and records what lessons.Plan decides, and knows no other module",
	},
	{
		from:    []string{"internal/traces/..."},
		mayOnly: []string{"api/...", "internal/traces/..."},
		why:     "traces turn facts into spans and know no module: the control plane reads the stores and hands the facts to it",
	},
	{
		from:    controlPlane,
		mustNot: append([]string{runnerSDK + "/..."}, runnerSide...),
		why:     "the control plane shares only the shared kernel with runners",
	},
	{
		from:    []string{"internal/engine/...", "internal/sources/...", "internal/factory/...", "internal/triggers/..."},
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

func TestImportsFollowTheDependencyRule(t *testing.T) {
	graph, libraries := importGraph(t)
	for _, problem := range check(graph, rules) {
		t.Error(problem)
	}
	for _, problem := range checkLibraries(libraries, metricsLibraries) {
		t.Error(problem)
	}
}

// metricsLibraries are the metrics libraries that only an adapter of the
// metrics port may import, so a module never records but through the port.
var metricsLibraries = libraryRule{
	libraries: []string{"github.com/prometheus/", "go.opentelemetry.io/otel/metric", "go.opentelemetry.io/otel/sdk/metric"},
	only:      []string{"internal/metrics/..."},
	why:       "a module records through the metrics port, and only its adapters may use a metrics library",
}

// Test files are left out: a test may reach across layers to set up what it
// checks. The graph holds the imports from this module, and libraries every
// other import.
func importGraph(t *testing.T) (graph, libraries map[string][]string) {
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
	graph, libraries = map[string][]string{}, map[string][]string{}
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
			} else {
				libraries[path] = append(libraries[path], imported)
			}
		}
	}
	if len(graph) < 10 {
		t.Fatalf("go list found %d packages, which means it did not list the module", len(graph))
	}
	return graph, libraries
}
