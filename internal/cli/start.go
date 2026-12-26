package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/controlplane"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/database/dsn"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/fleet"
	"github.com/LeonBerner/tsune/internal/identity"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
	"github.com/spf13/cobra"
)

type startFlags struct {
	role, ghLogin, tokenFile string
	namesTokenFile           bool
}

func newStartCommand(options *commandOptions) *cobra.Command {
	var flags startFlags
	command := &cobra.Command{
		Use:   "start",
		Short: "Start the Tsune control plane",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			flags.namesTokenFile = command.Flags().Changed(tokenFileFlag)
			return start(command.Context(), options, flags)
		},
	}
	command.Flags().StringVar(&flags.role, "role", controlplane.RoleAll.String(), "the part of the control plane to run: "+controlplane.Roles()+". A role other than all needs PostgreSQL")
	command.Flags().StringVar(&flags.ghLogin, "gh-login", "", "yes or no: whether Tsune may use the stored login of the GitHub CLI when GH_TOKEN is not set. Tsune keeps the answer for the next start")
	command.Flags().StringVar(&flags.tokenFile, tokenFileFlag, "", "with PostgreSQL, the file for the token of the commands on this machine")
	return command
}

func start(ctx context.Context, options *commandOptions, flags startFlags) error {
	role, err := controlplane.ParseRole(flags.role)
	if err != nil {
		return err
	}
	if err := checkLoginAnswer(flags.ghLogin); err != nil {
		return err
	}
	tsuneConfig, err := loadConfig(options)
	if err != nil {
		return err
	}
	var tokenFile string
	if flags.namesTokenFile {
		if tokenFile, err = checkTokenFile(tsuneConfig, flags.tokenFile); err != nil {
			return err
		}
	}
	folder := tsuneConfig.Server.FactoryFolder()
	loaded, err := factory.LoadFor(folder, tsuneConfig.Server.EffectiveDefaultPipeline(), tsuneConfig.Repositories())
	if err != nil {
		return fmt.Errorf("load factory:\n%s\nRun tsune setup check%s to check a fix without starting", factory.WithoutDirectory(err, folder.Path), configFlag(options.configPath))
	}
	log := newTimestampWriter(options.stderr, time.Now)
	prepareFolder := sync.OnceValue(func() error {
		if options.configPath == "" {
			if err := prepareDefaultFolder(log); err != nil {
				return err
			}
		}
		return refuseForeignState(tsuneConfig.Path())
	})
	login := loginOfGitHubCLI{options: options, configPath: tsuneConfig.Path(), log: log, prepareFolder: prepareFolder}
	if tsuneConfig, err = login.withGitHubLogin(ctx, tsuneConfig, flags.ghLogin); err != nil {
		return err
	}
	if tsuneConfig, err = controlplane.NameAccount(ctx, tsuneConfig); err != nil {
		if advice := loginAdvice(options); errors.Is(err, controlplane.ErrNoGitHubToken) && advice != "" {
			return fmt.Errorf("%w. Or, %s", err, advice)
		}
		return err
	}
	if err := prepareFolder(); err != nil {
		return err
	}
	db, err := openDatabaseOf(tsuneConfig, log)
	if err != nil {
		return err
	}
	defer db.Close()
	server := &startedServer{options: options, config: tsuneConfig, factory: loaded, role: role, tokenFile: tokenFile, log: log}
	if err := server.open(ctx, db); err != nil {
		return err
	}
	return server.serve(ctx)
}

type startedServer struct {
	options *commandOptions
	config  config.Config
	factory *factory.Factory
	role    controlplane.Role
	log     io.Writer
	// tokenFile is empty when the person named none.
	tokenFile string

	people        *identity.Store
	saved         *factory.Store
	plane         *controlplane.Server
	commandsToken string
}

func (s *startedServer) open(ctx context.Context, db *database.DB) error {
	changes, err := db.Channel(ctx, "changes")
	if err != nil {
		return err
	}
	store := jobstore.New(db)
	runners := fleet.New(db, store)
	s.people, s.saved = identity.New(db, runners), factory.NewStore(db, store)
	fmt.Fprintf(s.log, "tsune: %s\n", s.factory.Folder.Summary())
	fmt.Fprintf(s.log, "tsune: works on GitHub as %s, %s\n", s.config.GitHub.Handle, whatNamesTheAccount(s.config.GitHub))
	var outside []controlplane.Option
	if holdsLoopback {
		outside = append(outside, controlplane.WithLoopbackHeld())
	}
	stores := controlplane.Stores{Workflows: s.config.Server.Database, Jobs: store, Leases: database.NewLeases(db), Changes: changes, Identity: s.people, Fleet: runners, Factory: s.saved, Database: db}
	if s.plane, err = controlplane.New(s.config, stores, s.factory, s.options.version, s.log, outside...); err != nil {
		return err
	}
	s.warnAboutProxies(ctx)
	if s.tokenFile != "" {
		named := namedTokenFile{people: s.people, path: s.tokenFile, configPath: s.config.Path(), flag: configFlag(s.options.configPath), role: s.role, log: s.log}
		return named.ensure(ctx)
	}
	if !dsn.IsPostgres(s.config.Server.Database) {
		if s.commandsToken, err = ensureCommandsToken(ctx, s.people, s.config.Path(), s.log); err != nil {
			fmt.Fprintf(s.log, "tsune: warning: the commands on this machine have no token: %s\n", err)
		}
	}
	return nil
}

// Linux lets no other program take the loopback address beside a wildcard, and refuses a second listener of our own.
const holdsLoopback = runtime.GOOS != "linux"

func (s *startedServer) warnAboutProxies(ctx context.Context) {
	if warning := controlplane.PublicTokenSignInWarning(ctx, s.config, net.DefaultResolver); warning != "" {
		fmt.Fprintf(s.log, "tsune: warning: %s\n", warning)
	}
	own, _ := net.InterfaceAddrs()
	routes, _ := os.ReadFile("/proc/net/route")
	for _, warning := range controlplane.TrustedProxyWarnings(s.config.Server.TrustedProxies, own, controlplane.DefaultGateways(string(routes))) {
		fmt.Fprintf(s.log, "tsune: warning: %s\n", warning)
	}
}

func (s *startedServer) serve(ctx context.Context) error {
	hints := s.hints(ctx)
	serving, stopServing := context.WithCancel(context.WithoutCancel(ctx))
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
	defer context.AfterFunc(ctx, stop)()
	return s.plane.Serve(serving, s.role, func(address net.Addr) {
		state.Lock()
		defer state.Unlock()
		if serving.Err() == nil {
			if held, err := writeControlPlaneState(s.config, address); err == nil {
				release = held
			} else {
				fmt.Fprintf(s.log, "tsune: warning: the commands on this machine cannot find this control plane: %s\n", err)
			}
		}
		fmt.Fprintf(s.log, "tsune: control plane listening on %s\n", controlPlaneURL(address.String(), s.config.Server.TLSCert != ""))
		for _, hint := range hints {
			fmt.Fprintf(s.log, "tsune: %s\n", hint)
		}
	})
}

func (s *startedServer) hints(ctx context.Context) (hints []string) {
	flag := configFlag(s.options.configPath)
	if s.role != controlplane.RoleAll {
		hints = append(hints, fmt.Sprintf("running the %s role", s.role))
	}
	if !s.config.Auth.GitHub.Enabled && !hasActiveOperatorToken(ctx, s.people, s.commandsToken) {
		hints = append(hints, "hint: you have no operator token to sign in with yet; create one: tsune token create <name>"+flag)
	}
	if connectsNoRepository(ctx, s.config, s.saved) {
		hints = append(hints, "hint: no repository is connected, so no job can start; connect one: tsune project add <owner/name>"+flag,
			fmt.Sprintf("hint: or add it to github.repositories in %s, then run tsune reload%s", s.config.Path(), flag))
	}
	switch token, source := s.config.GitHub.Token(os.Getenv); {
	case s.config.GitHub.App != nil:
	case source == config.GitHubCLI:
		var runner string
		if s.options.configPath != "" {
			runner = configFlag(filepath.Join(filepath.Dir(s.config.Path()), runnerFile))
		}
		hints = append(hints, "hint: a runner does not get your login of the GitHub CLI. To let a runner and its steps use it too, start the runner with GH_TOKEN=$(gh auth token) tsune runner start"+runner)
	case token == "":
		warning := "warning: neither github.app nor GH_TOKEN is configured, so nothing works on GitHub; configure github.app in config.yaml, or export GH_TOKEN and start again"
		if advice := loginAdvice(s.options); advice != "" {
			warning += ". Or, " + advice
		}
		hints = append(hints, warning)
	}
	return hints
}

func whatNamesTheAccount(github config.GitHub) string {
	names := github.HandleFrom()
	if names == config.GitHubCLI {
		return "the account of your login of the GitHub CLI"
	}
	if names != config.GitHubHandleSetting && names != config.GitHubHandleEnv {
		return "the account of the token in " + names
	}
	account := "the account that " + names + " names"
	if _, from := github.Token(os.Getenv); from == config.GitHubCLI && github.App == nil {
		account += ", with your login of the GitHub CLI"
	}
	return account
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
