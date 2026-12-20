// Package controlplane serves the HTTP API and owns the job engine.
package controlplane

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgejo"
	githubforge "github.com/LeonBerner/jidoka/internal/forge/github"
	"github.com/LeonBerner/jidoka/internal/forge/labeltracker"
	"github.com/LeonBerner/jidoka/internal/githubapp"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/insights"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	lessonstore "github.com/LeonBerner/jidoka/internal/lessons/store"
	"github.com/LeonBerner/jidoka/internal/metrics/prometheus"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/LeonBerner/jidoka/internal/sources"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

//go:embed all:web/dist
var webAssets embed.FS

const (
	maxRequestBytes           = 1 << 20
	httpShutdownTimeout       = 6 * time.Second
	backgroundShutdownTimeout = 2 * time.Second
	httpReadHeaderTimeout     = 5 * time.Second
	httpReadTimeout           = 30 * time.Second
	httpWriteTimeout          = 120 * time.Second
	httpIdleTimeout           = 60 * time.Second
	defaultRetentionInterval  = time.Hour
)

// Server never starts an agent.
type Server struct {
	mu       sync.RWMutex
	reloadMu sync.Mutex
	config   config.Config
	store    *jobstore.Store
	runs     *runstore.Store
	insights *insights.Insights
	// leases elect the leader that runs the background workers.
	leases   *database.Leases
	identity *identity.Store
	fleet    *fleet.Store
	// factoryStore keeps the automations and projects added in the app. The
	// factory field is the factory loaded from disk.
	factoryStore *factory.Store
	engine       *engine.Engine
	orchestrator orchestrator.Orchestrator
	// durable is the orchestrator: it runs each job as a DBOS workflow on the
	// leader (ADR 0013).
	durable  *engine.Durable
	intake   *sources.Intake
	schedule *sources.Schedule
	// access says whether the forge lets a person have Jidoka write.
	access *access.Checker
	feed   *feed
	// looks keeps runner streams that a change woke from looking for a run when
	// one of the same kind just found none (empty_looks.go).
	looks emptyLooks
	// changes and outgoing share changes with the other processes (changes.go).
	changes  *database.Channel
	outgoing *watcher
	// process names this process on the changes channel, so it ignores its own.
	process string
	version string
	log     io.Writer
	// linear and githubIssues are nil when they are off.
	linear               *sources.Poller
	linearChanged        chan struct{}
	githubIssues         *sources.Poller
	githubIssuesChanged  chan struct{}
	forgejoIssues        []*sources.Poller
	forgejoIssuesChanged chan struct{}
	now                  func() time.Time
	factory              *factory.Factory
	// app is nil when there is no GitHub App.
	app               githubApp
	appKeyHash        [32]byte
	forges            forge.Forges
	csrf              *http.CrossOriginProtection
	auditLog          *auditLogger
	githubOAuthBase   string
	githubAPIBase     string
	oauthHTTPClient   *http.Client
	githubCache       githubLookupCache
	githubSem         chan struct{}
	leaderCfg         leaderConfig
	bgWorkers         func(context.Context)
	retentionInterval time.Duration
	// runnerBackstop is how often a runner that waits for a run looks again
	// without being woken. Tests shorten it.
	runnerBackstop time.Duration
	// sendTimeout is how long one message of a stream may take to reach its
	// client. Tests shorten it.
	sendTimeout time.Duration
	// metrics is what telemetry.metrics_listen serves, nil when it is empty.
	metrics *prometheus.Registry
	// gauges are the leader's figures about the queue, the fleet and the outbox.
	gauges queueGauges
	// served is what this process records of its own work, and calls times
	// what it asks of forges, trackers and collectors.
	served *served
	calls  calls
	// gaugeInterval is how often the leader reads them. Tests shorten it.
	gaugeInterval time.Duration
	// metricsListening hears the metrics listener's address. Tests set it.
	metricsListening func(net.Addr)
	// ignoredForward is the senders not in server.trusted_proxies whose
	// X-Forwarded-For origin has logged that it ignored.
	ignoredForward ignoredSenders
}

type serverState struct {
	config        config.Config
	factory       *factory.Factory
	app           githubApp
	appKeyHash    [32]byte
	forges        forge.Forges
	linear        *sources.Poller
	githubIssues  *sources.Poller
	forgejoIssues []*sources.Poller
}

func (s *Server) state() serverState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return serverState{
		config:        s.config,
		factory:       s.factory,
		app:           s.app,
		appKeyHash:    s.appKeyHash,
		forges:        s.forges,
		linear:        s.linear,
		githubIssues:  s.githubIssues,
		forgejoIssues: s.forgejoIssues,
	}
}

// notify tells a poller loop its pollers changed. A nil channel means the
// server runs no loops, as in tests.
func notify(changed chan struct{}) {
	if changed == nil {
		return
	}
	select {
	case changed <- struct{}{}:
	default:
	}
}

// runPollers runs the current pollers until ctx ends, and starts them over
// with the new ones each time they change.
func (s *Server) runPollers(ctx context.Context, current func() []*sources.Poller, changed <-chan struct{}) {
	for {
		pollers := current()
		if len(pollers) == 0 {
			select {
			case <-ctx.Done():
				return
			case <-changed:
				continue
			}
		}
		pollCtx, cancelPoll := context.WithCancel(ctx)
		var running sync.WaitGroup
		for _, poller := range pollers {
			running.Go(func() { poller.Run(pollCtx) })
		}
		select {
		case <-ctx.Done():
			cancelPoll()
			running.Wait()
			return
		case <-changed:
			cancelPoll()
			running.Wait()
		}
	}
}

// The engine tells these trackers what happened to the jobs they started.
func (s *Server) trackers() []tracker.Tracker {
	state := s.state()
	var trackers []tracker.Tracker
	for _, poller := range append([]*sources.Poller{state.linear, state.githubIssues}, state.forgejoIssues...) {
		if poller != nil {
			trackers = append(trackers, poller.Tracker)
		}
	}
	return trackers
}

func pollerList(poller *sources.Poller) []*sources.Poller {
	if poller == nil {
		return nil
	}
	return []*sources.Poller{poller}
}

func (s *Server) runLinear(ctx context.Context) {
	s.runPollers(ctx, func() []*sources.Poller { return pollerList(s.state().linear) }, s.linearChanged)
}

func (s *Server) runGitHubIssues(ctx context.Context) {
	s.runPollers(ctx, func() []*sources.Poller { return pollerList(s.state().githubIssues) }, s.githubIssuesChanged)
}

func (s *Server) runForgejoIssues(ctx context.Context) {
	s.runPollers(ctx, func() []*sources.Poller { return s.state().forgejoIssues }, s.forgejoIssuesChanged)
}

// Stores are all opened on one database. A test that serves none of a module
// leaves it nil.
type Stores struct {
	// Workflows is the database DBOS keeps the jobs' workflows in: Jidoka's
	// own, as server.database names it, a SQLite file or a PostgreSQL URL.
	Workflows string
	Jobs      *jobstore.Store
	Runs      *runstore.Store
	Leases    *database.Leases
	// Changes carries what each process commits to the other processes that
	// share a PostgreSQL database. It is nil on SQLite, where one process runs
	// every role.
	Changes  *database.Channel
	Identity *identity.Store
	Fleet    *fleet.Store
	Factory  *factory.Store
	Lessons  *lessonstore.Store
	// Database is the database the stores share, whose pool the metrics
	// report. A test may leave it nil.
	Database *database.DB
}

// mayStartJobs reports whether the team member with a GitHub login may
// start jobs, so the corrections they make count toward a lesson.
func mayStartJobs(people *identity.Store) func(context.Context, string) (bool, error) {
	if people == nil {
		return nil
	}
	return func(ctx context.Context, login string) (bool, error) {
		user, err := people.FindUserByIDOrLogin(ctx, login)
		if errors.Is(err, identity.ErrNotFound) || (err == nil && !strings.EqualFold(user.GitHubLogin(), login)) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return people.MayStartJobs(ctx, user.ID)
	}
}

func New(jidokaConfig config.Config, stores Stores, loaded *factory.Factory, version string, log io.Writer) (*Server, error) {
	store := stores.Jobs
	if jidokaConfig.GitHub.Handle == "" {
		return nil, errors.New("github.handle is required")
	}
	if err := validateAuthStartup(jidokaConfig); err != nil {
		return nil, err
	}
	if err := loaded.ValidateFor(jidokaConfig); err != nil {
		return nil, err
	}
	if err := checkAddedHomes(context.Background(), jidokaConfig, stores.Factory); err != nil {
		return nil, err
	}
	app, appKeyHash, err := loadAppWithHash(jidokaConfig, loaded)
	if err != nil {
		return nil, err
	}
	registry, meter := newMeter(jidokaConfig.Telemetry)
	measured := newCalls(meter)
	forges := measured.measureForges(newForges(app, jidokaConfig.Forges))
	intake := &sources.Intake{
		Forges:          forges,
		Store:           store,
		Runs:            stores.Runs,
		FactoryStore:    stores.Factory,
		DefaultPipeline: jidokaConfig.Server.EffectiveDefaultPipeline(),
		Repositories:    jidokaConfig.Repositories(),
		Pipelines:       loaded.Pipeline,
	}
	spans, err := startTraces(jidokaConfig.Telemetry, store, version)
	if err != nil {
		return nil, err
	}
	spans = measured.measureExporter(spans)
	if stores.Database != nil {
		measurePool(meter, stores.Database.Pool())
	}
	// The engine tells the trackers that are on when it delivers, caps each project's
	// running jobs at each claim, and asks whether a project auto-merges before each merge, so
	// it reads all three through the server, which reload changes.
	var server *Server
	checker := newAccess(stores.Identity, func() *Server { return server })
	jobEngine := engine.New(engine.Options{
		Access:         checker,
		Store:          store,
		Runs:           stores.Runs,
		Snapshots:      stores.Factory,
		Fleet:          stores.Fleet,
		Factory:        loaded,
		RunTimeout:     jidokaConfig.Server.RunDeadline(),
		QueueTimeout:   jidokaConfig.Server.QueueDeadline(),
		Handle:         jidokaConfig.GitHub.Handle,
		StewardRetries: jidokaConfig.GitHub.StewardRetryLimit(),
		Forges:         forges,
		NotifyWebhook:  jidokaConfig.Notify.Webhook,
		Traces:         spans,
		Trigger: func(ctx context.Context, req engine.TriggerRequest) (jobstore.Job, bool, error) {
			tk, created, err := intake.Trigger(ctx, sources.TriggerRequest{
				Key:         req.Key,
				Pipeline:    req.Pipeline,
				Repo:        req.Repo,
				Title:       req.Title,
				Prompt:      req.Prompt,
				Vars:        req.Vars,
				ParentJobID: req.ParentJobID,
				MergeSHA:    req.MergeSHA,
				SourceURL:   req.SourceURL,
				By:          req.By,
				ActsFor:     req.ActsFor,
				Later:       req.Later,
			})
			if errors.Is(err, sources.ErrInvalidRequest) {
				return tk, created, fmt.Errorf("%w: %w", engine.ErrPermanentTrigger, err)
			}
			return tk, created, err
		},
		Trackers:    func() []tracker.Tracker { return server.trackers() },
		Home:        func(ctx context.Context, repo string) (string, error) { return server.projectHome(ctx, repo) },
		Projects:    func(ctx context.Context, repo string) ([]string, error) { return server.homeProjects(ctx, repo) },
		ProjectCaps: func(ctx context.Context) (jobstore.ProjectCaps, error) { return server.projectCaps(ctx) },
		AutoMerges:  func(ctx context.Context, repo string) (bool, error) { return server.projectAutoMerge(ctx, repo) },
		DailyBudgets: func(ctx context.Context, job jobstore.Job) (*runnerv1.Budget, *runnerv1.Budget, error) {
			return server.dailyBudgets(ctx, job)
		},
		Lessons:      stores.Lessons,
		MayStartJobs: mayStartJobs(stores.Identity),
		Writer: func(ctx context.Context, repo forge.RepoRef, account forge.Account, jobID string, commands bool) (ship.Writer, error) {
			return server.commentWriter(ctx, repo, account, jobID, commands)
		},
		PublicURL: jidokaConfig.Server.PublicURL,
		Metrics:   meter,
		Log:       log,
	})
	linear, err := linearPoller(context.Background(), jidokaConfig, loaded, intake, store, log)
	if err != nil {
		return nil, err
	}
	ghIssues, err := githubIssuesPoller(jidokaConfig, loaded, app, checker, intake, store, log)
	if err != nil {
		return nil, err
	}
	forgejoIssues, err := forgejoIssuesPollers(jidokaConfig, loaded, checker, intake, store, log)
	if err != nil {
		return nil, err
	}
	measured.measurePollers(append([]*sources.Poller{linear, ghIssues}, forgejoIssues...))
	durable, err := engine.NewDurable(jobEngine, stores.Workflows)
	if err != nil {
		return nil, err
	}
	intake.Orchestrator = durable
	schedule := sources.NewSchedule(store, stores.Factory, stores.Identity.MayStartJobs, loaded.Automations, log)
	schedule.Intake = intake
	server = &Server{
		access:               checker,
		linear:               linear,
		linearChanged:        make(chan struct{}, 1),
		githubIssues:         ghIssues,
		githubIssuesChanged:  make(chan struct{}, 1),
		forgejoIssues:        forgejoIssues,
		forgejoIssuesChanged: make(chan struct{}, 1),
		now:                  time.Now,
		runnerBackstop:       defaultRunnerBackstop,
		sendTimeout:          defaultSendTimeout,
		config:               jidokaConfig,
		store:                store,
		runs:                 stores.Runs,
		insights:             insights.New(stores.Jobs, stores.Runs),
		leases:               stores.Leases,
		identity:             stores.Identity,
		fleet:                stores.Fleet,
		factoryStore:         stores.Factory,
		engine:               jobEngine,
		orchestrator:         durable,
		durable:              durable,
		forges:               forges,
		intake:               intake,
		schedule:             schedule,
		feed:                 newFeed(),
		changes:              stores.Changes,
		outgoing:             newWatcher(""),
		process:              newHolderID(),
		version:              version,
		factory:              loaded,
		appKeyHash:           appKeyHash,
		log:                  log,
		csrf:                 http.NewCrossOriginProtection(),
		auditLog:             newAuditLogger(log),
		githubOAuthBase:      defaultGitHubOAuthBase,
		githubAPIBase:        defaultGitHubAPIBase,
		oauthHTTPClient:      &http.Client{Timeout: 10 * time.Second},
		githubSem:            make(chan struct{}, maxConcurrentGitHubLookups),
		metrics:              registry,
		gauges:               newQueueGauges(meter),
		served:               newServed(meter),
		calls:                measured,
	}
	if app != nil {
		server.app = app
	}
	if store != nil {
		store.OnChange(func(job, run string) { server.announce(change{job: job, run: run}) })
	}
	if stores.Runs != nil {
		stores.Runs.OnOutput(func(job, run string) { server.announce(change{job: job, run: run, output: true}) })
	}
	if log != nil {
		if config.IsPostgresURL(jidokaConfig.Server.Database) {
			fmt.Fprintf(log, "jidoka: storage backend: postgres (%s)\n", config.RedactDatabaseURL(jidokaConfig.Server.Database))
		} else if jidokaConfig.Server.Database != "" {
			fmt.Fprintf(log, "jidoka: storage backend: sqlite (%s)\n", jidokaConfig.Server.Database)
		}
	}
	if warning := factory.WarningLine(loaded.Updates); warning != "" {
		fmt.Fprintf(log, "jidoka: warning: %s\n", warning)
	}
	if warning := proxySignInWarning(jidokaConfig); warning != "" {
		fmt.Fprintf(log, "jidoka: warning: %s\n", warning)
	}
	if stores.Identity != nil && publicAuthActive(jidokaConfig) {
		if hasLegacy, err := stores.Identity.HasActiveRoleAllToken(context.Background()); err == nil && hasLegacy {
			fmt.Fprintf(log, "jidoka: warning: active legacy role-less token(s) exist and will be rejected on this public deployment; replace them with typed operator or --runner tokens\n")
		}
	}
	return server, nil
}

// validateAuthStartup enforces fail-closed public deployment guardrails:
//   - Non-loopback server.public_url must be https://, so tokens and sessions
//     never cross the network in the clear.
//   - Non-loopback server.public_url requires auth.github.enabled: true unless
//     auth.allow_token_only_public: true is explicitly set.
//   - A listener beyond loopback without server.public_url gets no Host check,
//     so it requires auth.allow_token_only_public: true as well.
//   - auth.github.enabled: true requires server.public_url and OAuth env secrets.
//   - auth.proxy.header requires JIDOKA_PROXY_SECRET.
func validateAuthStartup(cfg config.Config) error {
	if !isLoopbackListen(cfg.Server.Listen) && cfg.Server.PublicURL == "" && !cfg.Auth.AllowTokenOnlyPublic {
		return fmt.Errorf("refusing to start listening on %q, beyond this machine, without server.public_url: set it to the address people use, or set auth.allow_token_only_public: true if token sign-in at any address is intended", cfg.Server.Listen)
	}
	if isPublicNonLoopback(cfg.Server.PublicURL) && !strings.HasPrefix(cfg.Server.PublicURL, "https://") {
		return fmt.Errorf("refusing to start on non-loopback server.public_url %q: it must start with https://. Serve HTTPS with server.tls_cert and server.tls_key or a proxy in front, or keep the control plane on 127.0.0.1 and reach it over SSH", cfg.Server.PublicURL)
	}
	if isPublicNonLoopback(cfg.Server.PublicURL) && !cfg.Auth.GitHub.Enabled && !cfg.Auth.AllowTokenOnlyPublic {
		return fmt.Errorf("refusing to start on non-loopback server.public_url %q without auth.github.enabled: true (set auth.allow_token_only_public: true only if you intentionally want token-only public auth)", cfg.Server.PublicURL)
	}
	if cfg.Auth.GitHub.Enabled {
		if cfg.Server.PublicURL == "" {
			return errors.New("server.public_url is required when auth.github.enabled is true")
		}
		if err := cfg.Auth.CheckCredentials(); err != nil {
			return err
		}
	}
	return cfg.Auth.Proxy.Check()
}

// linearPoller checks the Linear section against the factory and the
// connected repositories, so a mistake stops startup instead of dropping work.
// A connected repository is one in github.repositories or one added in
// Settings → Projects.
func linearPoller(ctx context.Context, jidokaConfig config.Config, loaded *factory.Factory, intake *sources.Intake, store *jobstore.Store, log io.Writer) (*sources.Poller, error) {
	linear := jidokaConfig.Linear
	if !linear.Enabled() {
		return nil, nil
	}
	if err := linear.CheckCredentials(); err != nil {
		return nil, err
	}
	pipeline := linear.EffectivePipeline()
	if pipeline == "" {
		pipeline = jidokaConfig.Server.EffectiveDefaultPipeline()
	}
	loadedPipeline, ok := loaded.Pipeline(pipeline)
	if !ok {
		return nil, fmt.Errorf("linear.pipeline %q is not in the factory", pipeline)
	}
	if required := loadedPipeline.RequiredInputs(); len(required) > 0 {
		return nil, fmt.Errorf("linear.pipeline %q declares required inputs (%s) and cannot be used with Linear", pipeline, strings.Join(required, ", "))
	}
	connected, err := intake.Connected(ctx)
	if err != nil {
		return nil, fmt.Errorf("list connected repositories: %w", err)
	}
	for _, mapping := range []struct {
		key   string
		repos map[string]string
	}{{"projects", linear.Projects}, {"teams", linear.Teams}} {
		names := slices.Sorted(maps.Keys(mapping.repos))
		for _, name := range names {
			repository := mapping.repos[name]
			if !slices.ContainsFunc(connected, func(listed string) bool { return strings.EqualFold(listed, repository) }) {
				return nil, fmt.Errorf("linear.%s.%s: %s is not a connected repository; add it to github.repositories or in Settings → Projects", mapping.key, name, repository)
			}
		}
	}
	tracker := &sources.Linear{Token: linear.Token, AppUserID: linear.AppUserID}
	if linear.UsesClientCredentials() {
		// The first poll, at startup, fetches the token.
		tracker.Credentials = &sources.LinearCredentials{ClientID: linear.ClientID, ClientSecret: linear.ClientSecret}
	}
	return &sources.Poller{
		Tracker:        tracker,
		Rules:          sources.TrackerRules{DefaultPipeline: pipeline, Projects: linear.Projects, Teams: linear.Teams},
		Senders:        sources.AllowedUsers{Tracker: tracker.Name(), IDs: linear.AllowedUsers},
		Intake:         intake,
		Store:          store,
		Interval:       linear.Poll,
		MaxJobsPerHour: linear.MaxJobsPerHour,
		Log:            log,
	}, nil
}

// The poller is backed by the GitHub App's installation token or by GH_TOKEN.
func githubIssuesPoller(jidokaConfig config.Config, loaded *factory.Factory, app *githubapp.App, access *access.Checker, intake *sources.Intake, store *jobstore.Store, log io.Writer) (*sources.Poller, error) {
	ghIssues := jidokaConfig.GitHubIssues
	if !ghIssues.Enabled() {
		return nil, nil
	}
	token := ghIssues.Token
	if app == nil && token == "" {
		token = strings.TrimSpace(os.Getenv(config.GitHubTokenEnv))
		if token == "" {
			token = strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
		}
	}
	if app == nil && token == "" {
		return nil, fmt.Errorf("github_issues: configure github.app or set %s in the environment", config.GitHubTokenEnv)
	}
	pipeline := ghIssues.EffectivePipeline()
	if pipeline == "" {
		pipeline = jidokaConfig.Server.EffectiveDefaultPipeline()
	}
	loadedPipeline, ok := loaded.Pipeline(pipeline)
	if !ok {
		return nil, fmt.Errorf("github_issues.pipeline %q is not in the factory", pipeline)
	}
	if required := loadedPipeline.RequiredInputs(); len(required) > 0 {
		return nil, fmt.Errorf("github_issues.pipeline %q declares required inputs (%s) and cannot be used with GitHub Issues", pipeline, strings.Join(required, ", "))
	}
	repos := ghIssues.Repositories
	if len(repos) == 0 {
		repos = jidokaConfig.GitHub.Repositories
	}
	if len(repos) == 0 {
		return nil, errors.New("github_issues: set at least one repository in github.repositories")
	}
	watched := make([]string, 0, len(repos))
	for _, repo := range repos {
		idx := slices.IndexFunc(jidokaConfig.GitHub.Repositories, func(listed string) bool {
			return strings.EqualFold(listed, repo)
		})
		if idx < 0 {
			return nil, fmt.Errorf("github_issues.repositories: %s must also be listed in github.repositories", repo)
		}
		canonical := jidokaConfig.GitHub.Repositories[idx]
		if !slices.ContainsFunc(watched, func(seen string) bool { return strings.EqualFold(seen, canonical) }) {
			watched = append(watched, canonical)
		}
	}
	// The token's account claims issues. GitHub assigns no GitHub App.
	assignee := jidokaConfig.GitHub.Handle
	if app != nil {
		assignee = ""
	}
	tracker, err := githubforge.NewIssues(app, labeltracker.Options{
		Repositories:    watched,
		Label:           ghIssues.EffectiveLabel(),
		InProgressLabel: ghIssues.InProgressLabel,
		Assignee:        assignee,
		Log:             log,
	})
	if err != nil {
		return nil, fmt.Errorf("github_issues: %w", err)
	}
	return &sources.Poller{
		Tracker: tracker,
		Rules: sources.TrackerRules{
			DefaultPipeline: pipeline,
			Repositories:    watched,
		},
		Senders:        sources.ForgeSenders{Access: access, Host: forge.GitHubHost},
		Intake:         intake,
		Store:          store,
		Interval:       ghIssues.PollInterval(),
		MaxJobsPerHour: ghIssues.EffectiveMaxJobsPerHour(),
		Log:            log,
	}, nil
}

func forgejoIssuesPollers(jidokaConfig config.Config, loaded *factory.Factory, access *access.Checker, intake *sources.Intake, store *jobstore.Store, log io.Writer) ([]*sources.Poller, error) {
	var pollers []*sources.Poller
	for index, entry := range jidokaConfig.Forges {
		issues := entry.Issues
		if issues == nil {
			continue
		}
		pipeline := forgeIssuesPipeline(jidokaConfig, *issues)
		loadedPipeline, ok := loaded.Pipeline(pipeline)
		if !ok {
			return nil, fmt.Errorf("forges[%d].issues.pipeline %q is not in the factory", index, pipeline)
		}
		if required := loadedPipeline.RequiredInputs(); len(required) > 0 {
			return nil, fmt.Errorf("forges[%d].issues.pipeline %q declares required inputs (%s) and cannot be used with issues", index, pipeline, strings.Join(required, ", "))
		}
		tracker, err := forgejo.NewIssues(
			forgejo.Options{Host: entry.Host, APIURL: entry.APIURL, Token: entry.Token, Handle: entry.Handle},
			store,
			labeltracker.Options{Repositories: slices.Clone(issues.Repositories), Label: issues.Label, InProgressLabel: issues.InProgressLabel, Log: log},
		)
		if err != nil {
			return nil, fmt.Errorf("forges[%d].issues: %w", index, err)
		}
		pollers = append(pollers, &sources.Poller{
			Tracker: tracker,
			Rules: sources.TrackerRules{
				DefaultPipeline: pipeline,
				Repositories:    slices.Clone(issues.Repositories),
			},
			Senders:        sources.ForgeSenders{Access: access, Host: entry.Host},
			Intake:         intake,
			Store:          store,
			Interval:       issues.PollInterval(),
			MaxJobsPerHour: issues.MaxJobsPerHour,
			Log:            log,
		})
	}
	return pollers, nil
}

func forgeIssuesPipeline(jidokaConfig config.Config, issues config.ForgeIssues) string {
	if issues.Pipeline != "" {
		return issues.Pipeline
	}
	return jidokaConfig.Server.EffectiveDefaultPipeline()
}

// The GitHub App's tokens last an hour. A local runner asks for a new one
// before each step, so no step may be allowed longer than that; the run as a
// whole may be. A Kubernetes run keeps the token it started with, and its
// connector refuses a run longer than one token. A pipeline may run on any
// forge, so with other forges configured a long step is only refused when a
// GitHub run reaches it.
func loadApp(jidokaConfig config.Config, loaded *factory.Factory) (*githubapp.App, error) {
	settings := jidokaConfig.GitHub.App
	if settings == nil {
		return nil, nil
	}
	if len(jidokaConfig.Forges) > 0 {
		return githubapp.Load(settings.ID, settings.PrivateKeyFile)
	}
	for _, name := range slices.Sorted(maps.Keys(loaded.Pipelines)) {
		if err := stepsFitInAToken(name, loaded.Pipelines[name], jidokaConfig.Server.RunDeadline()); err != nil {
			return nil, err
		}
	}
	return githubapp.Load(settings.ID, settings.PrivateKeyFile)
}

func stepsFitInAToken(name string, pipeline factory.Pipeline, runDeadline time.Duration) error {
	return pipeline.FitsInAToken(name, runDeadline, githubapp.TokenLifetime)
}

func newForges(app *githubapp.App, configured []config.Forge) forge.Forges {
	forges := forge.Forges{forge.GitHubHost: githubforge.New(app)}
	for _, entry := range configured {
		forges[entry.Host] = forgejo.New(forgejo.Options{Host: entry.Host, APIURL: entry.APIURL, Token: entry.Token, Handle: entry.Handle})
	}
	return forges
}

// SetPRInterval changes how often open pull requests are checked. Tests use it.
func (s *Server) SetPRInterval(interval time.Duration) {
	s.engine.PRInterval = interval
}

// SetPollInterval changes how often schedules and trackers are checked,
// before the server runs them. Tests use it.
func (s *Server) SetPollInterval(interval time.Duration) {
	s.schedule.Interval = interval
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, poller := range append(append(pollerList(s.linear), pollerList(s.githubIssues)...), s.forgejoIssues...) {
		poller.Interval = interval
	}
}

func (s *Server) Handler() http.Handler { return s.handler(RoleAll) }

func (s *Server) handler(role Role) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	if role != RoleScheduler {
		s.mountAPI(mux, role)
	}
	if role == RoleAll || role == RoleAPI {
		mux.HandleFunc("GET /auth/github/start", s.githubOAuthStart)
		mux.HandleFunc("GET /auth/github/callback", s.githubOAuthCallback)
		s.mountRunnerProtocol(mux)
		mux.Handle("/mcp", s.mcpHandler(mux))
		mux.Handle("/", http.FileServer(http.FS(mustSub(webAssets, "web/dist"))))
	}
	var handler http.Handler = s.proxyHeaders(s.csrfMiddleware(mux))
	cfg := s.state().config
	loopback := isLoopbackListen(cfg.Server.Listen)
	if cfg.Server.PublicURL != "" {
		handler = canonicalHostOnly(cfg.Server.PublicURL, handler)
	}
	if loopback {
		handler = loopbackHostOnly(publicURLHost(cfg.Server.PublicURL), handler)
	}
	return s.securityHeaders(handler)
}

func mustSub(files fs.FS, directory string) fs.FS {
	sub, err := fs.Sub(files, directory)
	if err != nil {
		panic(err)
	}
	return sub
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' blob: https://avatars.githubusercontent.com; font-src 'self'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		if isHTTPS(s.state().config, r) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if answersACaller(r.URL.Path) {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// answersACaller reports whether a path answers with something about whoever
// asked, so that no browser or proxy may keep it: the API, MCP and GitHub
// sign-in. Only the web app's own files can be cached.
func answersACaller(path string) bool {
	return strings.HasPrefix(path, "/api/") || path == "/mcp" || strings.HasPrefix(path, "/auth/")
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	if isPublicNonLoopback(s.state().config.Server.PublicURL) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"version": s.version})
}

func (s *Server) Serve(ctx context.Context, role Role, onListening func(net.Addr)) error {
	defer s.durable.Close()
	if role != RoleAll && s.changes == nil {
		return fmt.Errorf("--role=%s needs PostgreSQL: on SQLite one process runs every role", role)
	}
	sharing, stopSharing := context.WithCancel(ctx)
	shared, err := s.shareChanges(sharing)
	if err != nil {
		stopSharing()
		return err
	}
	defer func() { stopSharing(); shared() }()
	cfg := s.state().config
	listener, err := net.Listen("tcp", cfg.Server.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Server.Listen, err)
	}
	defer listener.Close()
	stopMetrics, err := s.serveMetrics(ctx, cfg.Telemetry, s.metricsListening)
	if err != nil {
		return err
	}
	if onListening != nil {
		onListening(listener.Addr())
	}
	httpServer := &http.Server{
		Handler:           s.handler(role),
		ReadHeaderTimeout: httpReadHeaderTimeout,
		ReadTimeout:       httpReadTimeout,
		WriteTimeout:      httpWriteTimeout,
		IdleTimeout:       httpIdleTimeout,
		Protocols:         serverProtocols(),
	}
	// Shutdown waits for every handler, and a stream never ends on its own.
	httpServer.RegisterOnShutdown(s.feed.close)
	served := make(chan error, 1)
	go func() {
		if cfg.Server.TLSCert != "" {
			served <- httpServer.ServeTLS(listener, cfg.Server.TLSCert, cfg.Server.TLSKey)
			return
		}
		served <- httpServer.Serve(listener)
	}()
	bgCtx, stopBG := context.WithCancel(ctx)
	defer stopBG()
	drainCtx, cancelDrain := context.WithCancel(context.Background())
	defer cancelDrain()
	bgDone := make(chan struct{})
	go func() {
		defer close(bgDone)
		if role.schedules() {
			checked := make(chan struct{})
			go func() {
				defer close(checked)
				for _, warning := range s.homeWarnings(bgCtx) {
					fmt.Fprintf(s.log, "jidoka: warning: %s\n", warning)
				}
			}()
			defer func() { <-checked }()
			s.runLeaderSupervisorWithDrain(bgCtx, drainCtx)
		}
	}()

	select {
	case err = <-served:
	case <-ctx.Done():
		// The background loops stop at once, while active HTTP requests drain.
		stopBG()
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), httpShutdownTimeout)
		defer cancel()
		err = errors.Join(httpServer.Shutdown(shutdown), <-served)
	}
	stopBG()
	drainBudget := s.leaderCfg.drainTimeout
	if drainBudget <= 0 {
		drainBudget = backgroundShutdownTimeout
	}
	drainTimer := time.AfterFunc(drainBudget, cancelDrain)
	defer drainTimer.Stop()
	<-bgDone
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return errors.Join(err, stopMetrics())
}

// A runner's stream needs HTTP/2, and a control plane behind a proxy that ends
// TLS is reached in the clear.
func serverProtocols() *http.Protocols {
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	protocols.SetUnencryptedHTTP2(true)
	return &protocols
}

func (s *Server) runAuthPrune(ctx context.Context) {
	if s.identity == nil {
		return
	}
	_ = s.identity.PruneExpiredAuth(ctx)
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = s.identity.PruneExpiredAuth(ctx)
		}
	}
}

func (s *Server) applyRetentionOnce(ctx context.Context) {
	if s.store == nil {
		return
	}
	defer s.pruneFactorySnapshots(ctx)
	serverCfg := s.state().config.Server
	expired, err := s.store.ApplyRetention(ctx, jobstore.Retention{
		Output:      serverCfg.OutputRetention(),
		Blobs:       serverCfg.BlobRetention(),
		Checkpoints: serverCfg.CheckpointRetention(),
	})
	if err != nil {
		if ctx.Err() == nil && s.log != nil {
			fmt.Fprintf(s.log, "jidoka: retention failed: %v\n", err)
		}
		return
	}
	if expired.Total() > 0 && s.log != nil {
		fmt.Fprintf(s.log, "jidoka: applied retention (compacted runs=%d events=%d patches=%d progress=%d checkpoints=%d snapshots=%d)\n",
			expired.CompactedRuns, expired.ActivityEvents, expired.Patches, expired.Progress, expired.Checkpoints, expired.Snapshots)
	}
}

// pruneFactorySnapshots deletes the factory snapshots that no queued or
// running run needs.
func (s *Server) pruneFactorySnapshots(ctx context.Context) {
	if s.engine == nil {
		return
	}
	deleted, err := s.engine.PruneSnapshots(ctx)
	if err != nil {
		if ctx.Err() == nil && s.log != nil {
			fmt.Fprintf(s.log, "jidoka: factory snapshot prune failed: %v\n", err)
		}
		return
	}
	if deleted > 0 && s.log != nil {
		fmt.Fprintf(s.log, "jidoka: pruned %d unused factory snapshots\n", deleted)
	}
}

func (s *Server) runRetention(ctx context.Context) {
	if s.store == nil {
		return
	}
	interval := s.retentionInterval
	if interval <= 0 {
		interval = defaultRetentionInterval
	}
	s.applyRetentionOnce(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.applyRetentionOnce(ctx)
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
