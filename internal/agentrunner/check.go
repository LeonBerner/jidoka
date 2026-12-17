package agentrunner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// checkStep proves a step can reach the repository on its forge with the
// runner's token. ParseRepo allows no quote in a host or path, so the clone
// URL is safe inside single quotes.
func checkStep(repo forge.RepoRef) string {
	return "git ls-remote '" + repo.CloneURL() + "' HEAD > /dev/null"
}

// checkJob is the job of the run Check makes up. The control plane knows no such
// job, and its own IDs never look like this.
const checkJob = "check"

// Check runs one real step on this runner and prints whether it worked.
func Check(ctx context.Context, executor Executor, runnerConfig config.Runner, repository string, output io.Writer) error {
	repo, err := forge.ParseRepo(repository)
	if err != nil {
		return err
	}
	// A runner that starts now would take the check for a lost run, so it must
	// wait for the check. One that already runs looked for lost runs when it
	// started, and the check can go beside it.
	if recoverer, ok := executor.(lostRunRecoverer); ok {
		lock, err := recoverer.Lock()
		switch {
		case err == nil:
			defer lock.Close()
		case !errors.Is(err, errDataDirectoryInUse):
			return err
		}
	}
	random := make([]byte, 12)
	if _, err := rand.Read(random); err != nil {
		return err
	}
	runID := "run_" + hex.EncodeToString(random)
	result := executor.Execute(ctx, runnerv1.RunRequest{
		RunID:         runID,
		JobID:         checkJob,
		Pipeline:      "check",
		Repository:    repo.String(),
		Branch:        "jidoka/check-" + hex.EncodeToString(random[:4]),
		Vars:          map[string]string{"repo": repo.String()},
		Prompt:        "This is a setup check.",
		Steps:         []runnerv1.Step{{Name: "reach-repository", Run: checkStep(repo)}},
		TimeoutMillis: time.Minute.Milliseconds(),
		GitName:       "jidoka-check",
		GitEmail:      "jidoka-check@users.noreply.github.com",
	})
	_ = os.RemoveAll(filepath.Join(runnerConfig.DataDirectory, "runs", runID))
	if result.State != runner.StateSucceeded {
		fmt.Fprintf(output, "failed: %s\n", result.Error)
		return errors.New("runner check failed")
	}
	fmt.Fprintf(output, "ok: a step reached %s, with %d variables from env and %d credentials\n", repo, len(runnerConfig.EffectiveEnv()), len(runnerConfig.Credentials))
	if store := warmStore(executor); store != nil {
		size, err := store.Size()
		if err != nil {
			return fmt.Errorf("measure the warm workspaces: %w", err)
		}
		fmt.Fprintf(output, "warm workspaces: %s in %s\n", byteSize(size), store.Directory())
	}
	return nil
}

// warmStore is where executor keeps its warm workspaces on this machine's
// disk, or nil when it keeps none there.
func warmStore(executor Executor) *runner.WarmStore {
	if keeper, ok := executor.(interface{ WarmStore() *runner.WarmStore }); ok {
		return keeper.WarmStore()
	}
	return nil
}

// byteSize is a size as a person reads it, such as 1.4 GiB.
func byteSize(size int64) string {
	value, unit := float64(size), 0
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	for value >= 1024 && unit < len(units)-1 {
		value, unit = value/1024, unit+1
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", size)
	}
	return fmt.Sprintf("%.1f %s", value, units[unit])
}
