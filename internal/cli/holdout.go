package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/spf13/cobra"
)

// defaultHoldoutTimeout stops held-out tests before a step's idle timeout,
// which would fail the run.
const defaultHoldoutTimeout = 10 * time.Minute

// newHoldoutCommand runs the tests the job an eval job replays added on the
// eval job's work and writes holdout.json, which the run reports. It exits 0
// whatever the tests do, so it never changes how the job ends.
func newHoldoutCommand(options *commandOptions) *cobra.Command {
	timeout := defaultHoldoutTimeout
	command := &cobra.Command{
		Use:   "holdout [--timeout DURATION] -- COMMAND [ARG...]",
		Short: "Run the tests that the replayed job added on an eval job's work and write holdout.json, inside a step",
		Long: "Run the held-out tests in an eval job's merge gate run:\n" +
			"  1. Fetch the pull request that merged the work of the job it replays ($JIDOKA_REPLAY_PR), with the step's own token.\n" +
			"  2. Copy the test files that its own commits changed over the workspace, and remove the ones they deleted.\n" +
			"  3. Run COMMAND from the repository's root, without the step's forge token. $JIDOKA_HOLDOUT_FILES holds the files, one to a line.\n" +
			"  4. Write " + ship.HoldoutFile + " with the files, the command, its exit code and the end of its output.\n\n" +
			"A test file is one of these: a Go _test.go file or a file under testdata/, a Python test_*.py or *_test.py, " +
			"a *.test.* or *.spec.* file, or a JavaScript or TypeScript file under __tests__/. With no merged pull request, " +
			"or none of its tests, nothing runs. Outside an eval job the command does nothing. It exits 0 no matter what the " +
			"tests do. It fails only when it cannot fetch the pull request or write " + ship.HoldoutFile + ".",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			control, err := controlDirectory("holdout")
			if err != nil {
				return err
			}
			base := os.Getenv("JIDOKA_BASE_SHA")
			if base == "" {
				fmt.Fprintln(options.stdout, "This is not an eval job, so no tests are held out.")
				return nil
			}
			number := 0
			if raw := os.Getenv("JIDOKA_REPLAY_PR"); raw != "" {
				if number, err = strconv.Atoi(raw); err != nil || number < 1 {
					return fmt.Errorf("JIDOKA_REPLAY_PR is %q, not a pull request number", raw)
				}
			}
			var root bytes.Buffer
			if stderr, err := runGit(cmd.Context(), &root, "rev-parse", "--show-toplevel"); err != nil {
				return fmt.Errorf("jidoka holdout runs in a repository: %s", strings.TrimSpace(stderr))
			}
			top := strings.TrimSpace(root.String())
			holdout, err := ship.Holdout(cmd.Context(), ship.HoldoutOptions{
				Git: func(ctx context.Context, stdout io.Writer, args ...string) (string, error) {
					return runGit(ctx, stdout, append([]string{"-C", top}, args...)...)
				},
				Run:         holdoutCommand(top, args, timeout, options),
				Command:     args,
				Base:        base,
				PullRequest: number,
				Control:     control,
				Log:         options.stdout,
			})
			if err != nil {
				return err
			}
			switch {
			case !holdout.Ran():
				fmt.Fprintf(options.stdout, "Wrote %s: no tests are held out\n", ship.HoldoutFile)
			case holdout.Passed:
				fmt.Fprintf(options.stdout, "Wrote %s: the held-out tests passed\n", ship.HoldoutFile)
			default:
				fmt.Fprintf(options.stdout, "Wrote %s: the held-out tests failed with exit code %d\n", ship.HoldoutFile, holdout.ExitCode)
			}
			return nil
		},
	}
	command.Flags().SetInterspersed(false)
	command.Flags().DurationVar(&timeout, "timeout", timeout, "stop the command after this long, which counts as failed")
	return command
}

// holdoutCommand runs args from directory with the held-out files in
// JIDOKA_HOLDOUT_FILES. It runs them without the step's forge token, since the
// tests run the eval job's own code. It stops the command after timeout. What
// it prints goes to the step's log, and its end, with the token masked, to
// holdout.json.
func holdoutCommand(directory string, args []string, timeout time.Duration, options *commandOptions) ship.HoldoutCommand {
	return func(ctx context.Context, files []string) (int, string) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		output := &tailBuffer{}
		command := exec.CommandContext(ctx, args[0], args[1:]...)
		command.Dir = directory
		command.Env = append(withoutForgeToken(os.Environ()), "JIDOKA_HOLDOUT_FILES="+strings.Join(files, "\n"))
		command.Stdout, command.Stderr = io.MultiWriter(options.stdout, output), io.MultiWriter(options.stderr, output)
		// A test binary the command started can hold its output open after it is stopped.
		command.WaitDelay = 10 * time.Second
		err := command.Run()
		code := 0
		var exit *exec.ExitError
		switch {
		case ctx.Err() != nil:
			code = -1
			fmt.Fprintf(output, "\njidoka holdout: stopped the command after %s\n", timeout)
		case errors.As(err, &exit):
			code = exit.ExitCode()
		case err != nil:
			code = -1
			fmt.Fprintf(output, "\njidoka holdout: %v\n", err)
		}
		var secrets []string
		for _, name := range tokenVariables() {
			if value := os.Getenv(name); value != "" {
				secrets = append(secrets, value)
			}
		}
		return code, runnerv1.MaskSecrets(output.String(), secrets...)
	}
}

// tailBuffer keeps the end of what is written to it, as much as holdout.json
// keeps. The command's two streams write to it at once.
type tailBuffer struct {
	mu   sync.Mutex
	tail []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tail = append(b.tail, p...)
	if extra := len(b.tail) - runnerv1.MaxHoldoutOutput; extra > 0 {
		b.tail = append(b.tail[:0], b.tail[extra:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.tail)
}
