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

// Check runs one real step on this runner and prints whether it worked.
func Check(ctx context.Context, executor Executor, runnerConfig config.Runner, repository string, output io.Writer) error {
	repo, err := forge.ParseRepo(repository)
	if err != nil {
		return err
	}
	random := make([]byte, 12)
	if _, err := rand.Read(random); err != nil {
		return err
	}
	runID := "run_" + hex.EncodeToString(random)
	result := executor.Execute(ctx, runnerv1.RunRequest{
		RunID:         runID,
		JobID:         "check",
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
	fmt.Fprintf(output, "ok: a step reached %s, with %d variables from env\n", repo, len(runnerConfig.EffectiveEnv()))
	return nil
}
