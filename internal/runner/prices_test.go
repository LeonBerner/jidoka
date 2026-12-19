package runner

import (
	"os"
	"path/filepath"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// Steps get the request's prices, never the runner's own, so jidoka agent
// prices an agent as the factory says.
func TestStepsGetTheRequestsPrices(t *testing.T) {
	for _, tc := range []struct {
		name   string
		prices []runnerv1.Price
		want   string
	}{
		{"priced", []runnerv1.Price{{Model: "gpt-5.2-codex", Input: 1.25, CachedInput: new(0.125), Output: 10}}, `prices=[{"model":"gpt-5.2-codex","input":1.25,"cached_input":0.125,"output":10}]` + "\n"},
		{"none", nil, "prices=\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := stepsRequest(runnerv1.Step{Name: "record", Run: `echo "prices=$JIDOKA_PRICES" > "$JIDOKA_DIR/../seen"`})
			request.Prices = tc.prices
			root := t.TempDir()
			workspace, err := PrepareWorkspace(WorkspaceOptions{
				Request: request, Root: root, GitHubToken: "token", Home: filepath.Join(root, "home"),
				Environment: []string{"PATH=" + os.Getenv("PATH"), runnerv1.PricesEnv + `=[{"model":"runner","input":1,"output":1}]`},
			})
			if err != nil {
				t.Fatal(err)
			}
			if result := RunSteps(t.Context(), request, workspace, t.TempDir()); result.State != StateSucceeded {
				t.Fatalf("result = %+v", result)
			}
			seen, err := os.ReadFile(filepath.Join(workspace.Control, "..", "seen"))
			if err != nil || string(seen) != tc.want {
				t.Fatalf("the step saw %q, want %q (err %v)", seen, tc.want, err)
			}
		})
	}
}

func TestARequestWithAPriceThatCannotPriceIsRefused(t *testing.T) {
	request := stepsRequest(runnerv1.Step{Name: "record", Run: "true"})
	request.Prices = []runnerv1.Price{{Model: "m", Input: -1, Output: 1}}
	root := t.TempDir()
	if _, err := PrepareWorkspace(WorkspaceOptions{Request: request, Root: root, GitHubToken: "token", Home: filepath.Join(root, "home")}); err == nil {
		t.Fatal("prepared a workspace for a price below zero")
	}
}
