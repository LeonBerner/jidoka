package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/LeonBerner/tsune/api/runner/sdk"
	"github.com/LeonBerner/tsune/internal/agentrunner"
	"github.com/LeonBerner/tsune/internal/config"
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
	var roleName, tokenFile string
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
			if command.Flags().Changed(tokenFileFlag) {
				if tokenFile, err = checkTokenFile(tsuneConfig, tokenFile); err != nil {
					return err
				}
			}
			folder := tsuneConfig.Server.FactoryFolder()
			loaded, err := factory.LoadFor(folder, tsuneConfig.Server.EffectiveDefaultPipeline(), tsuneConfig.Repositories())
			if err != nil {
				return fmt.Errorf("load factory:\n%s\nRun tsune setup check%s to check a fix without starting", factory.WithoutDirectory(err, folder.Path), configFlag(options.configPath))
			}
			if tsuneConfig, err = controlplane.NameAccount(command.Context(), tsuneConfig); errors.Is(err, controlplane.ErrNoGitHubToken) {
				return fmt.Errorf("%w. To use the token of the GitHub CLI, run GH_TOKEN=$(gh auth token) tsune start%s", err, configFlag(options.configPath))
			} else if err != nil {
				return err
			}
			log := newTimestampWriter(options.stderr, time.Now)
			if options.configPath == "" {
				if err := prepareDefaultFolder(log); err != nil {
					return err
				}
			}
			if err := refuseForeignState(tsuneConfig.Path()); err != nil {
				return err
			}
			db, err := openDatabaseOf(tsuneConfig, log)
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
			fmt.Fprintf(log, "tsune: %s\n", loaded.Folder.Summary())
			fmt.Fprintf(log, "tsune: works on GitHub as %s, %s\n", tsuneConfig.GitHub.Handle, whatNamesTheAccount(tsuneConfig.GitHub))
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
			if tokenFile != "" {
				named := namedTokenFile{people: people, path: tokenFile, configPath: tsuneConfig.Path(), flag: configFlag(options.configPath), role: role, log: log}
				if err := named.ensure(command.Context()); err != nil {
					return err
				}
			} else if !dsn.IsPostgres(tsuneConfig.Server.Database) {
				if commandsToken, err = ensureCommandsToken(command.Context(), people, tsuneConfig.Path(), log); err != nil {
					fmt.Fprintf(log, "tsune: warning: the commands on this machine have no token: %s\n", err)
				}
			}
			warnNoOperatorToken := !tsuneConfig.Auth.GitHub.Enabled && !hasActiveOperatorToken(command.Context(), people, commandsToken)
			warnNoGitHubAuth := tsuneConfig.GitHub.App == nil && forge.GitHubTokenVariable(os.Getenv) == ""
			hintNoRepository := connectsNoRepository(command.Context(), tsuneConfig, saved)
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
					fmt.Fprintf(log, "tsune: hint: you have no operator token to sign in with yet; create one: tsune token create <name>%s\n", configFlag(options.configPath))
				}
				if hintNoRepository {
					fmt.Fprintf(log, "tsune: hint: no repository is connected, so no job can start; add one to github.repositories in %s, then run tsune reload%s\n", tsuneConfig.Path(), configFlag(options.configPath))
				}
				if warnNoGitHubAuth {
					fmt.Fprintln(log, "tsune: warning: neither github.app nor GH_TOKEN is configured; configure github.app in config.yaml or export GH_TOKEN so GitHub operations work")
				}
			})
		},
	}
	start.Flags().StringVar(&roleName, "role", controlplane.RoleAll.String(), "the part of the control plane to run: "+controlplane.Roles()+". A role other than all needs PostgreSQL")
	start.Flags().StringVar(&tokenFile, tokenFileFlag, "", "with PostgreSQL, the file for the token of the commands on this machine")
	return start
}

func whatNamesTheAccount(github config.GitHub) string {
	switch from := github.HandleFrom(); from {
	case config.GitHubHandleSetting, config.GitHubHandleEnv:
		return "the account that " + from + " names"
	default:
		return "the account of the token in " + from
	}
}

func prepareDefaultFolder(log io.Writer) error {
	made, err := makeDefaultFolder()
	if err != nil {
		return err
	}
	folder, err := defaultFolder()
	if err != nil {
		return err
	}
	if made {
		fmt.Fprintf(log, "tsune: made %[1]s, a new folder with no settings. If your configuration is in another folder, stop Tsune. Then start it with --config, or give %[1]s another name and rename that folder to %[1]s\n", folder)
		return nil
	}
	if info, err := os.Stat(folder); err == nil && info.Mode().Perm()&0o022 != 0 {
		fmt.Fprintf(log, "tsune: warning: %s is open to changes by other users, who can then decide what Tsune runs; run chmod go-w %s\n", folder, shellWord(folder))
	}
	return nil
}

func connectsNoRepository(ctx context.Context, tsuneConfig config.Config, saved *factory.Store) bool {
	added, err := saved.Projects(ctx)
	return err == nil && len(added)+len(tsuneConfig.Repositories()) == 0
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
