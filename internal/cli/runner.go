package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/LeonBerner/tsune/api/runner/sdk"
	"github.com/LeonBerner/tsune/internal/agentrunner"
	"github.com/LeonBerner/tsune/internal/controlplane"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/database/dsn"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/fleet"
	"github.com/LeonBerner/tsune/internal/forge"
	githubforge "github.com/LeonBerner/tsune/internal/forge/github"
	"github.com/LeonBerner/tsune/internal/identity"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
	"github.com/LeonBerner/tsune/internal/runner"
	"github.com/LeonBerner/tsune/internal/step/contract"
	"github.com/spf13/cobra"
)

func newStartCommand(options *commandOptions) *cobra.Command {
	var roleName string
	start := &cobra.Command{
		Use:   "start",
		Short: "Start the Tsune control plane",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			role, err := controlplane.ParseRole(roleName)
			if err != nil {
				return err
			}
			tsuneConfig, err := loadConfig(options)
			if err != nil {
				return err
			}
			folder := tsuneConfig.Server.FactoryFolder()
			loaded, err := factory.LoadFor(folder, tsuneConfig.Server.EffectiveDefaultPipeline(), tsuneConfig.Repositories())
			if err != nil {
				return fmt.Errorf("load factory:\n%s\nRun tsune factory check to check a fix without starting", factory.WithoutDirectory(err, folder.Path))
			}
			if err := refuseForeignState(tsuneConfig.Path()); err != nil {
				return err
			}
			db, err := openDatabaseOf(tsuneConfig)
			if err != nil {
				return err
			}
			defer db.Close()
			changes, err := db.Channel(command.Context(), "changes")
			if err != nil {
				return err
			}
			store := jobstore.New(db)
			runners := fleet.New(db, store)
			people := identity.New(db, runners)
			saved := factory.NewStore(db, store)
			log := newTimestampWriter(options.stderr, time.Now)
			fmt.Fprintf(log, "tsune: %s\n", loaded.Folder.Summary())
			var outside []controlplane.Option
			// Linux lets no other program take the loopback address beside a wildcard, and refuses a second listener of our own.
			if runtime.GOOS != "linux" {
				outside = append(outside, controlplane.WithLoopbackHeld())
			}
			server, err := controlplane.New(tsuneConfig, controlplane.Stores{Workflows: tsuneConfig.Server.Database, Jobs: store, Leases: database.NewLeases(db), Changes: changes, Identity: people, Fleet: runners, Factory: saved, Database: db}, loaded, options.version, log, outside...)
			if err != nil {
				return err
			}
			if warning := controlplane.PublicTokenSignInWarning(command.Context(), tsuneConfig, net.DefaultResolver); warning != "" {
				fmt.Fprintf(log, "tsune: warning: %s\n", warning)
			}
			own, _ := net.InterfaceAddrs()
			routes, _ := os.ReadFile("/proc/net/route")
			for _, warning := range controlplane.TrustedProxyWarnings(tsuneConfig.Server.TrustedProxies, own, controlplane.DefaultGateways(string(routes))) {
				fmt.Fprintf(log, "tsune: warning: %s\n", warning)
			}
			var commandsToken string
			if !dsn.IsPostgres(tsuneConfig.Server.Database) {
				if commandsToken, err = ensureCommandsToken(command.Context(), people, tsuneConfig.Path(), log); err != nil {
					fmt.Fprintf(log, "tsune: warning: the commands on this machine have no token: %s\n", err)
				}
			}
			warnNoOperatorToken := !tsuneConfig.Auth.GitHub.Enabled && !hasActiveOperatorToken(command.Context(), people, commandsToken)
			warnNoGitHubAuth := tsuneConfig.GitHub.App == nil &&
				strings.TrimSpace(os.Getenv(forge.GitHubTokenEnv)) == "" &&
				strings.TrimSpace(os.Getenv("GITHUB_TOKEN")) == ""
			serving, stopServing := context.WithCancel(context.WithoutCancel(command.Context()))
			var state sync.Mutex
			release := func() {}
			// The address stops counting before the port is free, so no command sends a token to the next program there.
			stop := func() {
				state.Lock()
				defer state.Unlock()
				release()
				stopServing()
			}
			defer stop()
			defer context.AfterFunc(command.Context(), stop)()
			return server.Serve(serving, role, func(address net.Addr) {
				state.Lock()
				defer state.Unlock()
				if serving.Err() == nil {
					if held, err := writeControlPlaneState(tsuneConfig, address); err == nil {
						release = held
					} else {
						fmt.Fprintf(log, "tsune: warning: the commands on this machine cannot find this control plane: %s\n", err)
					}
				}
				listenURL := controlPlaneURL(address.String(), tsuneConfig.Server.TLSCert != "")
				fmt.Fprintf(log, "tsune: control plane listening on %s\n", listenURL)
				if role != controlplane.RoleAll {
					fmt.Fprintf(log, "tsune: running the %s role\n", role)
				}
				if warnNoOperatorToken {
					fmt.Fprintln(log, "tsune: hint: you have no operator token to sign in with yet; create one: tsune token create <name>")
				}
				if warnNoGitHubAuth {
					fmt.Fprintln(log, "tsune: warning: neither github.app nor GH_TOKEN is configured; configure github.app in config.yaml or export GH_TOKEN so GitHub operations work")
				}
			})
		},
	}
	start.Flags().StringVar(&roleName, "role", controlplane.RoleAll.String(), "the part of the control plane to run: "+controlplane.Roles()+". A role other than all needs PostgreSQL")
	return start
}

func hasActiveOperatorToken(ctx context.Context, people *identity.Store, except string) bool {
	tokens, err := people.ListTokens(ctx)
	if err != nil {
		return true
	}
	for _, token := range tokens {
		if token.Name != except && token.RevokedAt == nil && identity.Allows(token.Role, identity.RoleOperator) {
			return true
		}
	}
	return false
}

func newRunnerCommand(options *commandOptions) *cobra.Command {
	root := &cobra.Command{Use: "runner", Short: "Run agents for a control plane"}
	root.AddCommand(&cobra.Command{
		Use:   "start",
		Short: "Start taking work from the control plane",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			runnerConfig, executor, err := loadRunner(command.Context(), options)
			if err != nil {
				return err
			}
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
			runnerConfig, executor, err := loadRunner(command.Context(), options)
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

func loadRunner(ctx context.Context, options *commandOptions) (agentrunner.Settings, sdk.Executor, error) {
	runnerConfig, err := loadRunnerConfig(options)
	if err != nil {
		return agentrunner.Settings{}, nil, err
	}
	mode := fs.FileMode(0o700)
	if len(runnerConfig.StepUsers) > 0 {
		mode = 0o711
	}
	if err := prepareStateFor(options.configPath, mode, runnerConfig.TokenFile, runnerConfig.DataDirectory); errors.Is(err, errForeignState) {
		return agentrunner.Settings{}, nil, err
	} else if err != nil {
		fmt.Fprintf(options.stderr, "tsune: warning: %s\n", err)
	}
	var executor sdk.Executor
	switch {
	case runnerConfig.Kubernetes != nil:
		executor, err = agentrunner.NewKubernetes(runnerConfig)
	case runnerConfig.Docker != nil:
		executor, err = agentrunner.NewDocker(ctx, runnerConfig, options.stderr)
	default:
		executor, err = agentrunner.NewLocal(runnerConfig, options.stderr)
	}
	if err != nil {
		return runnerConfig, executor, err
	}
	if runnerConfig.Kubernetes == nil {
		warnAboutAgentToken(options.stderr, os.Getenv)
		// A failed scope lookup must not prevent the runner from taking work.
		if scopes, scopeErr := githubforge.TokenScopes(ctx); scopeErr == nil {
			warnAboutTokenScopes(options.stderr, scopes)
		}
	}
	return runnerConfig, executor, nil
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
