package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/LeonBerner/tsune/api/runner/sdk"
	"github.com/LeonBerner/tsune/internal/agentrunner"
	"github.com/LeonBerner/tsune/internal/forge"
	githubforge "github.com/LeonBerner/tsune/internal/forge/github"
	"github.com/LeonBerner/tsune/internal/runner"
	"github.com/LeonBerner/tsune/internal/step/contract"
	"github.com/spf13/cobra"
)

func newRunnerCommand(options *commandOptions) *cobra.Command {
	root := newGroup("runner", "Run agents for a control plane", "")
	root.AddCommand(&cobra.Command{
		Use:   "start",
		Short: "Start taking work from the control plane",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			runnerConfig, err := loadRunnerConfig(options)
			if err != nil {
				return err
			}
			settings, err := settingsPath(options.configPath, runnerFile)
			if err != nil {
				return err
			}
			if err := prepareRunnerState(options, runnerConfig); errors.Is(err, errNoFolder) {
				// A machine that only runs steps needs a token, and the advice of errNoFolder is for a server.
				return cmp.Or(checkRunnerToken(runnerConfig, settings), err)
			} else if err != nil {
				return err
			}
			executor, err := newExecutor(command.Context(), options, runnerConfig)
			if err != nil {
				return err
			}
			if err := checkRunnerToken(runnerConfig, settings); err != nil {
				return err
			}
			warnAboutSignIn(options.stderr, runnerConfig, settings)
			daemon, err := agentrunner.NewDaemon(runnerConfig, executor, options.stderr)
			if err != nil {
				return err
			}
			fmt.Fprintf(options.stderr, "tsune: runner connecting to %s\n", runnerConfig.ControlPlane)
			logRunnerStartup(options.stderr, runnerConfig, daemon)
			return daemon.Run(command.Context())
		},
	})
	var repository string
	check := &cobra.Command{
		Use:   "check",
		Short: "Run one step that reaches a repository, to prove this runner works",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			runnerConfig, err := loadRunnerConfig(options)
			if err != nil {
				return err
			}
			if err := prepareRunnerState(options, runnerConfig); err != nil {
				return err
			}
			executor, err := newExecutor(command.Context(), options, runnerConfig)
			if err != nil {
				return err
			}
			return agentrunner.Check(command.Context(), executor, runnerConfig, repository, options.stdout)
		},
	}
	check.Flags().StringVar(&repository, "repo", "", "repository to reach, as owner/name on GitHub or host/owner/name")
	_ = check.MarkFlagRequired("repo")
	root.AddCommand(check)
	return root
}

func checkRunnerToken(runnerConfig agentrunner.Settings, settings string) error {
	_, err := runnerConfig.Token()
	if errors.Is(err, fs.ErrNotExist) {
		var flag string
		server := filepath.Join(filepath.Dir(settings), configFile)
		if _, err := os.Stat(server); err == nil {
			flag = configFlagFor(server)
		}
		var elsewhere string
		if _, err := os.Stat(filepath.Dir(settings)); errors.Is(err, fs.ErrNotExist) {
			elsewhere = ". If your settings are in another folder, name the runner.yaml there with --config"
		}
		return fmt.Errorf("%w. Make a token on the machine of the server with tsune token create <name> --runner%s, and save it in that file. For a server on another machine, set control_plane in %s%s", err, flag, settings, elsewhere)
	}
	return err
}

func warnAboutSignIn(stderr io.Writer, runnerConfig agentrunner.Settings, settings string) {
	if len(runnerConfig.Credentials)+len(runnerConfig.EffectiveEnv()) > 0 || runnerConfig.Login.Enabled {
		return
	}
	remedy := "name a key in credentials"
	if runnerConfig.Local() {
		remedy += ", or set login: true to use the logins on this machine,"
	}
	fmt.Fprintf(stderr, "tsune: warning: the agents of this runner have no way to sign in; %s in %s\n", remedy, settings)
}

func prepareRunnerState(options *commandOptions, runnerConfig agentrunner.Settings) error {
	mode := fs.FileMode(0o700)
	if len(runnerConfig.StepUsers) > 0 {
		mode = 0o711
	}
	err := prepareStateFor(options.configPath, mode, runnerConfig.TokenFile, runnerConfig.DataDirectory)
	if err == nil || errors.Is(err, errNoFolder) || errors.Is(err, errForeignState) {
		return err
	}
	fmt.Fprintf(options.stderr, "tsune: warning: %s\n", err)
	return nil
}

func newExecutor(ctx context.Context, options *commandOptions, runnerConfig agentrunner.Settings) (executor sdk.Executor, err error) {
	switch {
	case runnerConfig.Kubernetes != nil:
		return agentrunner.NewKubernetes(runnerConfig)
	case runnerConfig.Docker != nil:
		executor, err = agentrunner.NewDocker(ctx, runnerConfig, options.stderr)
	default:
		executor, err = agentrunner.NewLocal(runnerConfig, options.stderr)
	}
	if err == nil {
		warnAboutAgentToken(options.stderr, os.Getenv)
		// A failed scope lookup must not prevent the runner from taking work.
		if scopes, scopeErr := githubforge.TokenScopes(ctx, forge.GitHubToken(os.Getenv)); scopeErr == nil {
			warnAboutTokenScopes(options.stderr, scopes)
		}
	}
	return executor, err
}

func warnAboutAgentToken(stderr io.Writer, getenv func(string) string) {
	if strings.TrimSpace(getenv(forge.GitHubTokenEnv)) == "" || strings.TrimSpace(getenv(runner.ReadTokenEnv)) != "" {
		return
	}
	fmt.Fprintf(stderr, "tsune: warning: %s is set and %s is not, so the agents of a run on %s can push with it; set %s to a token that only reads, or give the control plane a GitHub App\n",
		forge.GitHubTokenEnv, runner.ReadTokenEnv, forge.GitHubTokenEnv, runner.ReadTokenEnv)
}

func warnAboutTokenScopes(stderr io.Writer, scopes []string) {
	if len(scopes) == 0 {
		return
	}
	var extra []string
	hasWorkflow := false
	for _, scope := range scopes {
		switch scope {
		// Classic tokens need repo for private repositories, or public_repo for
		// public ones, and workflow to push changes to .github/workflows/.
		case "repo", "public_repo":
		case "workflow":
			hasWorkflow = true
		default:
			extra = append(extra, scope)
		}
	}
	if len(extra) > 0 {
		fmt.Fprintf(stderr, "tsune: warning: the GitHub token has extra scopes: %s; use a token limited to the repositories the bot works on\n", strings.Join(extra, ", "))
	}
	if !hasWorkflow {
		fmt.Fprintln(stderr, "tsune: warning: the GitHub token has no workflow scope, so jobs cannot push changes to .github/workflows/; run gh auth refresh -s workflow")
	}
}

func logRunnerStartup(stderr io.Writer, runnerConfig agentrunner.Settings, daemon *agentrunner.Daemon) {
	harnesses, probed := daemon.InstalledHarnesses()
	harnessSummary := "unprobed (" + runnerConfig.Kind() + ")"
	if probed {
		if len(harnesses) == 0 {
			harnessSummary = "none"
		} else {
			harnessSummary = strings.Join(harnesses, ", ")
		}
	}
	labelSummary := "none"
	if len(runnerConfig.Labels) > 0 {
		labelSummary = strings.Join(runnerConfig.Labels, ", ")
	}
	fmt.Fprintf(stderr, "tsune: runner harnesses: %s; labels: %s\n", harnessSummary, labelSummary)
	if probed && len(harnesses) == 0 {
		checked := strings.Join(append(contract.HarnessNames(), runnerConfig.ACP...), ", ")
		if runnerConfig.Local() {
			fmt.Fprintf(stderr, "tsune: warning: no agent harnesses found on PATH (checked: %s); install a supported agent CLI and ensure it is on PATH\n", checked)
		} else {
			fmt.Fprintf(stderr, "tsune: warning: no agent harnesses found in runner image (checked: %s); agent steps will not be scheduled to this runner\n", checked)
		}
	}
}
