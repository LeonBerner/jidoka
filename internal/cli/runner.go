package cli

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/agentrunner"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	githubforge "github.com/LeonBerner/jidoka/internal/forge/github"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	lessonstore "github.com/LeonBerner/jidoka/internal/lessons/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/spf13/cobra"
)

func newStartCommand(options *commandOptions) *cobra.Command {
	var roleName string
	start := &cobra.Command{
		Use:   "start",
		Short: "Start the Jidoka control plane",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			role, err := controlplane.ParseRole(roleName)
			if err != nil {
				return err
			}
			jidokaConfig, err := config.LoadConfig(options.configPath)
			if err != nil {
				return err
			}
			loaded, err := factory.LoadFor(jidokaConfig.Server.Factory, jidokaConfig)
			if err != nil {
				return fmt.Errorf("load factory:\n%s\nRun jidoka factory check to check a fix without starting", factory.WithoutDirectory(err, jidokaConfig.Server.Factory))
			}
			db, err := database.Open(jidokaConfig.Server.Database)
			if err != nil {
				return err
			}
			defer db.Close()
			changes, err := db.Channel(command.Context(), "changes")
			if err != nil {
				return err
			}
			runs := runstore.New(db)
			store := jobstore.New(db, runs)
			runners := fleet.New(db, runs)
			people := identity.New(db, runners)
			// Queued and running runs use snapshots, and so do the eval jobs that keep one.
			saved := factory.NewStore(db, store)
			log := newTimestampWriter(options.stderr, time.Now)
			server, err := controlplane.New(jidokaConfig, controlplane.Stores{Workflows: jidokaConfig.Server.Database, Jobs: store, Runs: runs, Leases: database.NewLeases(db), Changes: changes, Identity: people, Fleet: runners, Factory: saved, Lessons: lessonstore.New(db), Database: db}, loaded, options.version, log)
			if err != nil {
				return err
			}
			if warning := controlplane.PublicTokenSignInWarning(command.Context(), jidokaConfig, net.DefaultResolver); warning != "" {
				fmt.Fprintf(log, "jidoka: warning: %s\n", warning)
			}
			// If the interfaces cannot be listed, a loopback entry still warns.
			own, _ := net.InterfaceAddrs()
			routes, _ := os.ReadFile("/proc/net/route")
			for _, warning := range controlplane.TrustedProxyWarnings(jidokaConfig.Server.TrustedProxies, own, controlplane.DefaultGateways(string(routes))) {
				fmt.Fprintf(log, "jidoka: warning: %s\n", warning)
			}
			warnNoOperatorToken := !jidokaConfig.Auth.GitHub.Enabled && !hasActiveOperatorToken(command.Context(), people)
			warnNoGitHubAuth := jidokaConfig.GitHub.App == nil &&
				strings.TrimSpace(os.Getenv(config.GitHubTokenEnv)) == "" &&
				strings.TrimSpace(os.Getenv("GITHUB_TOKEN")) == ""
			var cleanupState func()
			defer func() {
				if cleanupState != nil {
					cleanupState()
				}
			}()
			return server.Serve(command.Context(), role, func(address net.Addr) {
				cleanupState = writeControlPlaneState(jidokaConfig, address)
				listenURL := controlPlaneURL(address.String(), jidokaConfig.Server.TLSCert != "")
				fmt.Fprintf(log, "jidoka: control plane listening on %s\n", listenURL)
				if role != controlplane.RoleAll {
					fmt.Fprintf(log, "jidoka: running the %s role\n", role)
				}
				if warnNoOperatorToken {
					fmt.Fprintln(log, "jidoka: hint: no operator tokens exist yet; create one to sign in with: jidoka token create <name>")
				}
				if warnNoGitHubAuth {
					fmt.Fprintln(log, "jidoka: warning: neither github.app nor GH_TOKEN is configured; configure github.app in config.yaml or export GH_TOKEN so GitHub operations work")
				}
			})
		},
	}
	start.Flags().StringVar(&roleName, "role", controlplane.RoleAll.String(), "the part of the control plane to run: "+controlplane.Roles()+"; a role other than all needs PostgreSQL")
	return start
}

func hasActiveOperatorToken(ctx context.Context, people *identity.Store) bool {
	tokens, err := people.ListTokens(ctx)
	if err != nil {
		return true
	}
	for _, token := range tokens {
		if token.RevokedAt == nil && identity.Allows(token.Role, identity.RoleOperator) {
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
			fmt.Fprintf(options.stderr, "jidoka: runner connecting to %s\n", runnerConfig.ControlPlane)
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

func loadRunner(ctx context.Context, options *commandOptions) (config.Runner, agentrunner.Executor, error) {
	runnerConfig, err := config.LoadRunner(options.configPath)
	if err != nil {
		return config.Runner{}, nil, err
	}
	var executor agentrunner.Executor
	switch {
	case runnerConfig.Kubernetes != nil:
		executor, err = agentrunner.NewKubernetes(runnerConfig)
		return runnerConfig, executor, err
	case runnerConfig.Docker != nil:
		executor, err = agentrunner.NewDocker(ctx, runnerConfig, options.stderr)
	case runnerConfig.E2B != nil:
		executor, err = agentrunner.NewE2B(runnerConfig)
	default:
		executor, err = agentrunner.NewLocal(runnerConfig, options.stderr)
	}
	if err == nil {
		warnAboutAgentToken(options.stderr, os.Getenv)
		// A failed scope lookup must not prevent the runner from taking work.
		if scopes, scopeErr := githubforge.TokenScopes(ctx); scopeErr == nil {
			warnAboutTokenScopes(options.stderr, scopes)
		}
	}
	return runnerConfig, executor, err
}

// warnAboutAgentToken warns when a run on the runner's GH_TOKEN would leave
// its agents a token that can push: Jidoka cannot narrow a GH_TOKEN, so only a
// second token, JIDOKA_READ_TOKEN, gives them one that only reads. A run with
// a GitHub App token gets one from the control plane.
func warnAboutAgentToken(stderr io.Writer, getenv func(string) string) {
	if strings.TrimSpace(getenv(config.GitHubTokenEnv)) == "" || strings.TrimSpace(getenv(config.ReadTokenEnv)) != "" {
		return
	}
	fmt.Fprintf(stderr, "jidoka: warning: %s is set and %s is not, so the agents of a run on %s can push with it; set %s to a token that only reads, or give the control plane a GitHub App\n",
		config.GitHubTokenEnv, config.ReadTokenEnv, config.GitHubTokenEnv, config.ReadTokenEnv)
}

// warnAboutTokenScopes warns about a classic token's scopes. GitHub App and
// fine-grained tokens report no scopes, so they get no warning.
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
		fmt.Fprintf(stderr, "jidoka: warning: the GitHub token has extra scopes: %s; use a token limited to the repositories the bot works on\n", strings.Join(extra, ", "))
	}
	if !hasWorkflow {
		fmt.Fprintln(stderr, "jidoka: warning: the GitHub token has no workflow scope, so jobs cannot push changes to .github/workflows/; run gh auth refresh -s workflow")
	}
}

func logRunnerStartup(stderr io.Writer, runnerConfig config.Runner, daemon *agentrunner.Daemon) {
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
	fmt.Fprintf(stderr, "jidoka: runner harnesses: %s; labels: %s\n", harnessSummary, labelSummary)
	if probed && len(harnesses) == 0 {
		checked := strings.Join(append(harness.Names(), runnerConfig.ACP...), ", ")
		if runnerConfig.Local() {
			fmt.Fprintf(stderr, "jidoka: warning: no agent harnesses found on PATH (checked: %s); install a supported agent CLI and ensure it is on PATH\n", checked)
		} else {
			fmt.Fprintf(stderr, "jidoka: warning: no agent harnesses found in runner image (checked: %s); agent steps will not be scheduled to this runner\n", checked)
		}
	}
}
