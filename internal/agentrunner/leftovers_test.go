package agentrunner

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const readOnlyCache = `mkdir -p "$HOME/go/pkg/mod/m@v1" && touch "$HOME/go/pkg/mod/m@v1/go.mod" && chmod -R a-w "$HOME/go"`

func TestARunLeavesNothingItMadeReadOnly(t *testing.T) {
	for _, kind := range []runnerType{{"local", buildLocal}, {"docker", buildDocker}} {
		t.Run(kind.name, func(t *testing.T) {
			data := t.TempDir()
			t.Cleanup(func() { _ = runner.RemoveAll(data) })
			executor, _ := kind.build(t, data)
			for index, setup := range []string{readOnlyCache, readOnlyCache, readOnlyCache + "; exit 3"} {
				request := conformanceRequest(runnerv1.Step{Name: "cache", Run: readOnlyCache})
				request.RunID = fmt.Sprintf("run_%024x", index+1)
				request.Repository, request.Vars = "", nil
				request.Warm = &runnerv1.Warm{Key: strings.Repeat(fmt.Sprint(index+1), 64), Run: setup}
				if result := executor.Execute(t.Context(), request); result.State != runner.StateSucceeded {
					t.Fatalf("run %d: result = %+v", index+1, result)
				}
			}
			if left, err := os.ReadDir(filepath.Join(data, "work")); err != nil || len(left) != 0 {
				t.Fatalf("the runs left %v in work/, err = %v", left, err)
			}
			kept, err := filepath.Glob(filepath.Join(data, "warm", "*", "*", "*"))
			if err != nil || len(kept) != 1 || filepath.Base(kept[0]) != strings.Repeat("2", 64) {
				t.Fatalf("the store keeps %v, err = %v; want only the second key's warm workspace", kept, err)
			}
		})
	}
}
