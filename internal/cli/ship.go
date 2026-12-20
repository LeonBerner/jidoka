package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forgeauth"
	"github.com/LeonBerner/jidoka/internal/runner"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/spf13/cobra"
)

// newMergeCommand hands the job's pull request to the control plane, which
// merges it when the rules allow. The rules are code, so no agent decides
// whether a change merges.
func newMergeCommand(options *commandOptions) *cobra.Command {
	var withoutReview bool
	var requireGate bool
	command := &cobra.Command{
		Use:   "merge",
		Short: "Have the control plane merge the job's pull request once its checks pass, inside a step",
		Long: "Hand the open pull request on $JIDOKA_BRANCH to the control plane, with the verdict in review.json and the " +
			"optional merge-gate.json. Then end at once, so the runner does not wait on CI. The control plane merges the pull " +
			"request when all of these are true:\n" +
			"  - its project's auto-merge is on\n" +
			"  - the review accepted the change\n" +
			"  - the merge gate approved it, when there is one\n" +
			"  - every check passed\n" +
			"result.md says whether it will merge or stays open, and why.",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			control, err := controlDirectory("merge")
			if err != nil {
				return err
			}
			host, repo, err := stepForge("merge")
			if err != nil {
				return err
			}
			return ship.Merge(command.Context(), ship.MergeOptions{
				Control:       control,
				Branch:        os.Getenv("JIDOKA_BRANCH"),
				AutoMerge:     os.Getenv("JIDOKA_AUTO_MERGE") == "true",
				WithoutReview: withoutReview,
				RequireGate:   requireGate,
				Head:          workspaceHead(command.Context()),
				Handoff:       handoff(),
				Forge:         host,
				Repo:          repo,
				Log:           options.stdout,
			})
		},
	}
	command.Flags().BoolVar(&withoutReview, "without-review", false, "merge when there is no review.json, for pipelines with no review step")
	command.Flags().BoolVar(&requireGate, "require-gate", false, "require a valid merge-gate.json before auto-merging")
	return command
}

// handoff is the descriptor the runner opened for this merge step to hand
// the pull request over on, or nil when it opened none. It is closed on exec,
// so git and anything else the step starts in the workspace never get it.
func handoff() io.Writer {
	fd, err := strconv.Atoi(os.Getenv(runnerv1.HandoffFDEnv))
	if err != nil || fd < 3 {
		return nil
	}
	syscall.CloseOnExec(fd)
	return os.NewFile(uintptr(fd), "handoff")
}

// newPushCommand checks the change and pushes the job's branch. A push that is
// held or that the forge rejects fails the step with the reason. So a job whose
// work never reached the forge fails.
func newPushCommand(options *commandOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "push",
		Short: "Check the change and push the job's branch to origin, inside a step",
		Long: "Push the job's branch in these steps:\n" +
			"  1. Name $JIDOKA_STARTED_BY as co-author on the job's commits that are not on origin yet.\n" +
			"  2. Check what the branch changes beyond $JIDOKA_BASE_REF (or origin/HEAD) against the pipeline's push guard.\n" +
			"  3. Push HEAD to origin and track it.\n\n" +
			"The push guard holds a change that touches a protected path, is over a limit, adds what looks like a secret or " +
			"does not pass the pipeline's scanner. Then the command pushes nothing, and the step fails with the findings. A " +
			"person can run the job again from the step and allow the push. When the push fails, the step fails and says what " +
			"GitHub answered.\n\n" +
			"Either way the command saves the commits beyond $JIDOKA_BASE_REF (or origin/HEAD) as " + runnerv1.PatchFile +
			" in the control directory, for git am. The job page links to this file. The command saves a branch with merge " +
			"commits as one commit of everything it changed, so it keeps a merge's conflict resolution.",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			control, err := controlDirectory("push")
			if err != nil {
				return err
			}
			base := os.Getenv("JIDOKA_BASE_REF")
			if base == "" {
				base = runnerv1.DefaultBaseRef
			}
			git := hardenedGit(command.Context())
			guard, err := pushGuard(base, options)
			if err != nil {
				return err
			}
			guard.Git = git
			return ship.Push(command.Context(), ship.PushOptions{
				Git:       git,
				Log:       options.stdout,
				Patch:     filepath.Join(control, runnerv1.PatchFile),
				Base:      base,
				Guard:     guard,
				Held:      filepath.Join(control, runnerv1.PushHeldFile),
				AllowedBy: os.Getenv(runnerv1.PushAllowedByEnv),
				Starter:   jobStarter(),
				Committer: os.Getenv("GIT_COMMITTER_EMAIL"),
			})
		},
	}
}

// pushGuard is the guard the step's environment asks for: the pipeline's
// policy, or the defaults when the runner gave none, and the step's secrets.
func pushGuard(base string, options *commandOptions) (*ship.Guard, error) {
	guard := &ship.Guard{Git: runGit, Base: base, Policy: ship.DefaultPushGuard()}
	if written := os.Getenv(runnerv1.PushGuardEnv); written != "" {
		guard.Policy = runnerv1.PushGuard{}
		if err := json.Unmarshal([]byte(written), &guard.Policy); err != nil {
			return nil, fmt.Errorf("read $%s: %w", runnerv1.PushGuardEnv, err)
		}
	}
	guard.Secrets = stepSecrets()
	values := secretValues(guard.Secrets)
	guard.Scan = func(ctx context.Context, command string, patch io.Reader) error {
		fmt.Fprintln(options.stdout, "▸ Run the scanner")
		var output bytes.Buffer
		shell := tokenlessShell(ctx, command)
		shell.Env = append(shell.Env, "JIDOKA_BASE_REF="+base)
		shell.Stdin, shell.Stdout, shell.Stderr = patch, &output, &output
		err := shell.Run()
		// Masked whole before it is cut, so no secret is cut into an unknown one.
		said := runnerv1.MaskSecrets(output.String(), values...)
		if extra := len(said) - maxScannerOutput; extra > 0 {
			said = "…" + strings.ToValidUTF8(said[extra:], "")
		}
		if said = strings.TrimSpace(said); said != "" {
			fmt.Fprintln(options.stdout, said)
		}
		return err
	}
	return guard, nil
}

// stepSecrets are the variables of the step that hold a secret: the forge
// token's, and the ones in the runner's env list.
func stepSecrets() []ship.Secret {
	var secrets []ship.Secret
	for _, name := range slices.Concat(tokenVariables(), strings.Split(os.Getenv(runnerv1.SecretNamesEnv), ",")) {
		if value := os.Getenv(name); value != "" {
			secrets = append(secrets, ship.Secret{Name: name, Value: value})
		}
	}
	return secrets
}

func secretValues(secrets []ship.Secret) []string {
	values := make([]string, len(secrets))
	for i, secret := range secrets {
		values[i] = secret.Value
	}
	return values
}

// maxScannerOutput is how much of the end of a scanner's output the step log
// shows.
const maxScannerOutput = 16 << 10

func newVerdictCommand(options *commandOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "verdict",
		Short: "Print the verdict in review.json, inside a step",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			control, err := controlDirectory("verdict")
			if err != nil {
				return err
			}
			review, err := ship.ReadReview(control)
			if err != nil {
				return err
			}
			fmt.Fprintln(options.stdout, review.Verdict)
			return nil
		},
	}
}

// The --tripwire checks are code on the git diff, so they can force human_review
// (high risk) regardless of what the LLM judge returned.
func newGateCommand(options *commandOptions) *cobra.Command {
	var tripwire bool
	var base string
	command := &cobra.Command{
		Use:   "gate",
		Short: "Validate and print the decision in merge-gate.json, inside a step",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			control, err := controlDirectory("gate")
			if err != nil {
				return err
			}
			gate, err := ship.ReadGate(control)
			if err != nil {
				return err
			}
			if tripwire {
				if !command.Flags().Changed("base") {
					if envBase := os.Getenv("JIDOKA_BASE_REF"); envBase != "" {
						base = envBase
					}
				}
				findings, err := ship.CheckTripwire(command.Context(), runGit, base)
				if err != nil {
					return err
				}
				gate, err = ship.ApplyTripwire(control, gate, findings)
				if err != nil {
					return err
				}
			}
			fmt.Fprintf(options.stdout, "%s (%s): %s\n", gate.Decision, gate.Risk, gate.Reason)
			return nil
		},
	}
	command.Flags().BoolVar(&tripwire, "tripwire", false, "enforce deterministic tripwire checks on the git diff")
	command.Flags().StringVar(&base, "base", "origin/HEAD", "base ref for tripwire diff checks")
	return command
}

// newCheckCommand runs the checks the repository declares. A failed check fails
// the step, so a change that fails them is never pushed.
func newCheckCommand(options *commandOptions) *cobra.Command {
	var base string
	command := &cobra.Command{
		Use:   "check",
		Short: "Run the checks that the repository declares and write checks.json, inside a step",
		Long: "Read " + ship.RepositoryChecksPath + " from the base branch, never from the change. Run every check that it " +
			"lists from the repository's root without the step's forge token, even after one fails. Then write " + ship.ChecksFile +
			" with each check's result, exit code and the end of its output. The step fails when a check failed, and its last " +
			"line names the ones that did. It also fails, and writes no " + ship.ChecksFile + ", when it cannot read the checks. " +
			"Without the file on the base branch there is nothing to run, and the step passes.",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			control, err := controlDirectory("check")
			if err != nil {
				return err
			}
			if !command.Flags().Changed("base") {
				if envBase := os.Getenv("JIDOKA_BASE_REF"); envBase != "" {
					base = envBase
				}
			}
			var root bytes.Buffer
			if stderr, err := runGit(command.Context(), &root, "rev-parse", "--show-toplevel"); err != nil {
				return fmt.Errorf("jidoka check runs in a repository: %s", strings.TrimSpace(stderr))
			}
			checks, err := ship.RunChecks(command.Context(), ship.ChecksOptions{
				Git:     runGit,
				Run:     repositoryCheck(strings.TrimSpace(root.String())),
				Base:    base,
				Control: control,
				Secrets: secretValues(stepSecrets()),
				Log:     options.stdout,
			})
			if err != nil {
				return err
			}
			if len(checks.Checks) == 0 {
				fmt.Fprintf(options.stdout, "%s has no %s, so there is nothing to check\n", base, ship.RepositoryChecksPath)
				return nil
			}
			if failed := checks.Failed(); len(failed) > 0 {
				return fmt.Errorf("%d of %d repository checks failed: %s", len(failed), len(checks.Checks), strings.Join(failed, ", "))
			}
			fmt.Fprintf(options.stdout, "All %d repository checks passed\n", len(checks.Checks))
			return nil
		},
	}
	command.Flags().StringVar(&base, "base", runnerv1.DefaultBaseRef, "base ref to read the repository's checks from")
	return command
}

// checkWaitDelay is how long a check's output may stay open once it ended.
var checkWaitDelay = 10 * time.Second

func repositoryCheck(directory string) ship.CheckCommand {
	return func(ctx context.Context, command string, output io.Writer) (int, error) {
		shell := tokenlessShell(ctx, command)
		shell.Dir = directory
		shell.Stdout, shell.Stderr = output, output
		// A program the check started, such as a build daemon, can hold its
		// output open after the check ends or is stopped.
		shell.WaitDelay = checkWaitDelay
		err := shell.Run()
		if errors.Is(err, exec.ErrWaitDelay) {
			return 0, nil // the check itself exited with 0
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.Exited() {
			return exit.ExitCode(), nil
		}
		return 0, err
	}
}

// newVerifyCommand runs the formal checks the change touches and writes
// verify.json, which jidoka merge reads. A check that fails or drifted holds
// the pull request, so no agent decides whether a broken property merges.
func newVerifyCommand(options *commandOptions) *cobra.Command {
	var base string
	command := &cobra.Command{
		Use:   "verify",
		Short: "Run the formal checks that the change touches and write verify.json, inside a step",
		Long: "Read the formal checks in " + ship.VerifyDir + "/ from the base branch, never from the change. Run each one " +
			"whose covers the change touches. Then write " + ship.VerifyFile + " with a pass, fail or drift result for each. " +
			"A check drifts when code that it covers changed after its sync_commit and the change does not update the check. " +
			"jidoka merge holds the pull request unless every check passed. Each command runs from the repository's root " +
			"without the step's forge token. The step fails only when it cannot look at the repository.",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			control, err := controlDirectory("verify")
			if err != nil {
				return err
			}
			if !command.Flags().Changed("base") {
				if envBase := os.Getenv("JIDOKA_BASE_REF"); envBase != "" {
					base = envBase
				}
			}
			var root bytes.Buffer
			if stderr, err := runGit(command.Context(), &root, "rev-parse", "--show-toplevel"); err != nil {
				return fmt.Errorf("jidoka verify runs in a repository: %s", strings.TrimSpace(stderr))
			}
			verification, err := ship.Verify(command.Context(), ship.VerifyOptions{
				Git:     runGit,
				Shell:   checkShell(strings.TrimSpace(root.String()), options),
				Base:    base,
				Control: control,
				Log:     options.stdout,
			})
			if err != nil {
				return err
			}
			counts := map[ship.Result]int{}
			for _, check := range verification.Checks {
				counts[check.Result]++
			}
			fmt.Fprintf(options.stdout, "Wrote %s: %d passed, %d failed, %d drifted\n", ship.VerifyFile, counts[ship.CheckPass], counts[ship.CheckFail], counts[ship.CheckDrift])
			return nil
		},
	}
	command.Flags().StringVar(&base, "base", runnerv1.DefaultBaseRef, "base ref to read the formal checks from and diff against")
	return command
}

func checkShell(directory string, options *commandOptions) ship.Shell {
	return func(ctx context.Context, command string) error {
		shell := tokenlessShell(ctx, command)
		shell.Dir = directory
		shell.Stdout, shell.Stderr = options.stdout, options.stderr
		return shell.Run()
	}
}

// tokenlessShell is command, to run with sh. A formal check and a repository
// check run the change's own code, and a scanner reads it. None needs the forge,
// so none gets the step's token.
func tokenlessShell(ctx context.Context, command string) *exec.Cmd {
	shell := exec.CommandContext(ctx, "sh", "-c", command)
	shell.Env = withoutForgeToken(os.Environ())
	return shell
}

// tokenVariables are the step's variables that hold a forge token: the job's own
// or one that reads another repository.
func tokenVariables() []string {
	var names []string
	for _, variable := range os.Environ() {
		if name, _, _ := strings.Cut(variable, "="); forgeauth.HoldsToken(name) {
			names = append(names, name)
		}
	}
	return names
}

// withoutForgeToken is environment without the variables that hold one of the
// step's forge tokens, for a command that runs the change's own code.
func withoutForgeToken(environment []string) []string {
	kept := []string{}
	for _, variable := range environment {
		name, _, _ := strings.Cut(variable, "=")
		if !forgeauth.HoldsToken(name) {
			kept = append(kept, variable)
		}
	}
	return kept
}

func controlDirectory(command string) (string, error) {
	control := os.Getenv("JIDOKA_DIR")
	if control == "" {
		return "", errors.New("jidoka " + command + " runs inside a step, where JIDOKA_DIR is set")
	}
	return control, nil
}

// workspaceHead is empty outside a repository.
func workspaceHead(ctx context.Context) string {
	var head bytes.Buffer
	if _, err := runGit(ctx, &head, "rev-parse", "--verify", "HEAD"); err != nil {
		return ""
	}
	return strings.TrimSpace(head.String())
}

// hardenedGit runs git with the step's token that writes. It runs no program
// that the repository's settings name, such as a pre-push hook, because an
// agent may write those settings. It reads the names of the settings once,
// which runs nothing.
func hardenedGit(ctx context.Context) ship.Git {
	var names bytes.Buffer
	_, _ = runGit(ctx, &names, "config", "--null", "--name-only", "--list")
	environment := runner.HardenedGitEnvironment(os.Environ(), strings.Split(names.String(), "\x00"))
	return func(ctx context.Context, stdout io.Writer, args ...string) (string, error) {
		var stderr bytes.Buffer
		command := exec.CommandContext(ctx, "git", args...)
		command.Env = environment
		command.Stdout = stdout
		command.Stderr = &stderr
		err := command.Run()
		return stderr.String(), err
	}
}

func runGit(ctx context.Context, stdout io.Writer, args ...string) (string, error) {
	return runGitWith(ctx, nil, stdout, args...)
}

// runGitWith returns what git wrote to stderr.
func runGitWith(ctx context.Context, stdin io.Reader, stdout io.Writer, args ...string) (string, error) {
	var stderr bytes.Buffer
	command := exec.CommandContext(ctx, "git", args...)
	command.Stdin = stdin
	command.Stdout = stdout
	command.Stderr = &stderr
	err := command.Run()
	return stderr.String(), err
}
