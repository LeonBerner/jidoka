// Package controlplane serves the HTTP API and owns the job engine.
package controlplane

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LeonBerner/tsune/internal/apicall"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/database/dsn"
	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/fleet"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/forge/forgejo"
	githubforge "github.com/LeonBerner/tsune/internal/forge/github"
	"github.com/LeonBerner/tsune/internal/forge/labeltracker"
	"github.com/LeonBerner/tsune/internal/githubapp"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/insights"
	"github.com/LeonBerner/tsune/internal/jobs/access"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
	"github.com/LeonBerner/tsune/internal/metrics/prometheus"
	"github.com/LeonBerner/tsune/internal/orchestrator"
	"github.com/LeonBerner/tsune/internal/sources"
	"github.com/LeonBerner/tsune/web"
)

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
	reloadMu     sync.Mutex
	outside      outside
	current      *current
	states       stateMaker
	store        *jobstore.Store
	insights     *insights.Insights
	leases       *database.Leases
	identity     *identity.Store
	fleet        *fleet.Store
	factoryStore *factory.Store
	engine       *engine.Engine
	orchestrator orchestrator.Orchestrator
	// durable is the orchestrator: it runs each job as a DBOS workflow on the
	// leader (ADR 0013).
	durable              *engine.Durable
	intake               *sources.Intake
	schedule             *sources.Schedule
	access               *access.Checker
	callers              apicall.Callers
	feed                 *feed
	changes              *database.Channel
	outgoing             *watcher
	process              string
	version              string
	serverID             string
	log                  io.Writer
	linearChanged        chan struct{}
	githubIssuesChanged  chan struct{}
	forgejoIssuesChanged chan struct{}
	now                  func() time.Time
	csrf                 *http.CrossOriginProtection
	auditLog             *apicall.AuditLog
	githubOAuthBase      string
	githubAPIBase        string
	oauthHTTPClient      *http.Client
	sendTimeout          time.Duration
	metrics              *prometheus.Registry
	gauges               queueGauges
	served               *served
	runners              *runnerProtocol
	calls                calls
	auth                 authenticator
	projects             connectedProjects
}

func (s *Server) state() *serverState { return s.current.state.Load() }

func notify(changed chan struct{}) {
	if changed == nil {
		return
	}
	select {
	case changed <- struct{}{}:
	default:
	}
}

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

type Stores struct {
	Workflows string
	Jobs      *jobstore.Store
	Leases    *database.Leases
	Changes   *database.Channel
	Identity  *identity.Store
	Fleet     *fleet.Store
	Factory   *factory.Store
	Database  *database.DB
}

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

func New(tsuneConfig config.Config, stores Stores, loaded *factory.Factory, version string, log io.Writer, options ...Option) (*Server, error) {
	outside := newOutside(options)
	store := stores.Jobs
	if tsuneConfig.GitHub.Handle == "" {
		return nil, errors.New("github.handle is required")
	}
	if err := validateAuthStartup(tsuneConfig); err != nil {
		return nil, err
	}
	if err := loaded.Validate(tsuneConfig.Server.EffectiveDefaultPipeline(), tsuneConfig.Repositories()); err != nil {
		return nil, err
	}
	serverID, err := stores.Database.ServerID(context.Background())
	if err != nil {
		return nil, err
	}
	registry, meter := newMeter(tsuneConfig.Telemetry)
	measured := newCalls(meter)
	now := &current{}
	from := &origins{current: now, log: log}
	audit := apicall.NewAuditLog(log, from.text)
	checker := newAccess(stores.Identity, now, audit, log)
	checker.Now = outside.now
	intake := &sources.Intake{Live: now, Store: store, FactoryStore: stores.Factory, Access: engine.JobAccess{Jobs: store, Access: checker}}
	states := stateMaker{outside: outside, calls: measured, access: checker, intake: intake, store: store, saved: stores.Factory, log: log}
	first, err := states.make(context.Background(), tsuneConfig, loaded)
	if err != nil {
		return nil, err
	}
	now.set(first)
	spans, err := startTraces(tsuneConfig.Telemetry, store, version)
	if err != nil {
		return nil, err
	}
	spans = measured.measureExporter(spans)
	measurePool(meter, stores.Database.Pool())
	jobEngine, err := engine.New(engine.Options{
		Access:        checker,
		Store:         store,
		Snapshots:     stores.Factory,
		Fleet:         stores.Fleet,
		Live:          now,
		Saved:         stores.Factory,
		NotifyWebhook: tsuneConfig.Notify.Webhook,
		Traces:        spans,
		Trigger: func(ctx context.Context, trigger record.Trigger) (record.Job, bool, error) {
			tk, created, err := intake.Trigger(ctx, trigger)
			if errors.Is(err, sources.ErrInvalidRequest) {
				return tk, created, fmt.Errorf("%w: %w", engine.ErrPermanentTrigger, err)
			}
			return tk, created, err
		},
		MayStartJobs: mayStartJobs(stores.Identity),
		Writer:       commentWriters{current: now, people: stores.Identity, access: checker}.writer,
		PublicURL:    tsuneConfig.Server.PublicURL,
		PRInterval:   outside.intervals.PullRequests,
		Metrics:      meter,
		Log:          log,
	})
	if err != nil {
		return nil, err
	}
	durable, err := engine.NewDurable(jobEngine, stores.Workflows)
	if err != nil {
		return nil, err
	}
	intake.Orchestrator = durable
	schedule := sources.NewSchedule(intake, stores.Identity.MayStartJobs, log)
	schedule.Now = outside.now
	if interval := outside.intervals.Sources; interval > 0 {
		schedule.Interval = interval
	}
	changed, metered := newFeed(), newServed(meter)
	signedIn := authenticator{current: now, identity: stores.Identity, origins: from, auditLog: audit}
	server := &Server{
		outside:              outside,
		access:               checker,
		callers:              apicall.Callers{People: stores.Identity, Access: checker, Jobs: store, Runs: store},
		linearChanged:        make(chan struct{}, 1),
		githubIssuesChanged:  make(chan struct{}, 1),
		forgejoIssuesChanged: make(chan struct{}, 1),
		now:                  outside.now,
		sendTimeout:          defaultSendTimeout,
		current:              now,
		auth:                 signedIn,
		states:               states,
		store:                store,
		insights:             insights.New(store),
		leases:               stores.Leases,
		identity:             stores.Identity,
		fleet:                stores.Fleet,
		factoryStore:         stores.Factory,
		projects:             connectedProjects{current: now, factoryStore: stores.Factory, lookups: newForgeLookups(now, outside.now)},
		engine:               jobEngine,
		orchestrator:         durable,
		durable:              durable,
		intake:               intake,
		schedule:             schedule,
		feed:                 changed,
		changes:              stores.Changes,
		outgoing:             newWatcher(""),
		process:              newHolderID(),
		version:              version,
		serverID:             serverID,
		log:                  log,
		csrf:                 http.NewCrossOriginProtection(),
		auditLog:             audit,
		githubOAuthBase:      outside.githubWeb,
		githubAPIBase:        outside.githubAPI,
		oauthHTTPClient:      newGitHubClient(),
		metrics:              registry,
		gauges:               newQueueGauges(meter),
		served:               metered,
		runners:              &runnerProtocol{auth: signedIn, engine: jobEngine, store: store, fleet: stores.Fleet, feed: changed, served: metered, backstop: outside.intervals.Runners, log: log},
		calls:                measured,
	}
	if store != nil {
		store.OnChange(func(job, run string) { server.announce(change{job: job, run: run}) })
		store.OnOutput(func(job, run string) { server.announce(change{job: job, run: run, output: true}) })
	}
	if log != nil {
		if dsn.IsPostgres(tsuneConfig.Server.Database) {
			fmt.Fprintf(log, "tsune: storage backend: postgres (%s)\n", dsn.Redact(tsuneConfig.Server.Database))
		} else if tsuneConfig.Server.Database != "" {
			fmt.Fprintf(log, "tsune: storage backend: sqlite (%s)\n", tsuneConfig.Server.Database)
		}
	}
	if warning := factory.WarningLine(loaded.Updates); warning != "" {
		fmt.Fprintf(log, "tsune: warning: %s\n", warning)
	}
	if warning := proxySignInWarning(tsuneConfig); warning != "" {
		fmt.Fprintf(log, "tsune: warning: %s\n", warning)
	}
	if stores.Identity != nil && publicAuthActive(tsuneConfig) {
		if hasLegacy, err := stores.Identity.HasActiveRoleAllToken(context.Background()); err == nil && hasLegacy {
			fmt.Fprintf(log, "tsune: warning: active legacy role-less token(s) exist and will be rejected on this public deployment; replace them with typed operator or --runner tokens\n")
		}
	}
	return server, nil
}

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
	if err := cfg.Server.TrustedProxies.Check(); err != nil {
		return err
	}
	return cfg.Auth.Proxy.Check()
}

func linearPoller(tsuneConfig config.Config, loaded *factory.Factory, projects factory.Projects, intake *sources.Intake, store *jobstore.Store, log io.Writer) (*sources.Poller, error) {
	linear := tsuneConfig.Linear
	if !linear.Enabled() {
		return nil, nil
	}
	if err := linear.CheckCredentials(); err != nil {
		return nil, err
	}
	pipeline := linear.EffectivePipeline()
	if pipeline == "" {
		pipeline = tsuneConfig.Server.EffectiveDefaultPipeline()
	}
	loadedPipeline, ok := loaded.Pipeline(pipeline)
	if !ok {
		return nil, fmt.Errorf("linear.pipeline %q is not in the factory", pipeline)
	}
	if required := loadedPipeline.RequiredInputs(); len(required) > 0 {
		return nil, fmt.Errorf("linear.pipeline %q declares required inputs (%s) and cannot be used with Linear", pipeline, strings.Join(required, ", "))
	}
	for _, mapping := range []struct {
		key   string
		repos map[string]string
	}{{"projects", linear.Projects}, {"teams", linear.Teams}} {
		names := slices.Sorted(maps.Keys(mapping.repos))
		for _, name := range names {
			repository := mapping.repos[name]
			if _, connected := projects.Of(repository); !connected {
				return nil, fmt.Errorf("linear.%s.%s: %s is not a connected repository; add it to github.repositories or in Settings → Projects", mapping.key, name, repository)
			}
		}
	}
	tracker := &sources.Linear{Token: linear.Token, AppUserID: linear.AppUserID}
	if linear.UsesClientCredentials() {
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

func githubIssuesPoller(tsuneConfig config.Config, loaded *factory.Factory, app *githubapp.App, access *access.Checker, intake *sources.Intake, store *jobstore.Store, log io.Writer) (*sources.Poller, error) {
	ghIssues := tsuneConfig.GitHubIssues
	if !ghIssues.Enabled() {
		return nil, nil
	}
	token := ghIssues.Token
	if app == nil && token == "" {
		token = strings.TrimSpace(os.Getenv(forge.GitHubTokenEnv))
		if token == "" {
			token = strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
		}
	}
	if app == nil && token == "" {
		return nil, fmt.Errorf("github_issues: configure github.app or set %s in the environment", forge.GitHubTokenEnv)
	}
	pipeline := ghIssues.EffectivePipeline()
	if pipeline == "" {
		pipeline = tsuneConfig.Server.EffectiveDefaultPipeline()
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
		repos = tsuneConfig.GitHub.Repositories
	}
	if len(repos) == 0 {
		return nil, errors.New("github_issues: set at least one repository in github.repositories")
	}
	watched := make([]string, 0, len(repos))
	for _, repo := range repos {
		idx := slices.IndexFunc(tsuneConfig.GitHub.Repositories, func(listed string) bool {
			return strings.EqualFold(listed, repo)
		})
		if idx < 0 {
			return nil, fmt.Errorf("github_issues.repositories: %s must also be listed in github.repositories", repo)
		}
		canonical := tsuneConfig.GitHub.Repositories[idx]
		if !slices.ContainsFunc(watched, func(seen string) bool { return strings.EqualFold(seen, canonical) }) {
			watched = append(watched, canonical)
		}
	}
	// The token's account claims issues. GitHub assigns no GitHub App.
	assignee := tsuneConfig.GitHub.Handle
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

func forgejoIssuesPollers(tsuneConfig config.Config, loaded *factory.Factory, access *access.Checker, intake *sources.Intake, store *jobstore.Store, log io.Writer) ([]*sources.Poller, error) {
	var pollers []*sources.Poller
	for index, entry := range tsuneConfig.Forges {
		issues := entry.Issues
		if issues == nil {
			continue
		}
		pipeline := forgeIssuesPipeline(tsuneConfig, *issues)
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

func forgeIssuesPipeline(tsuneConfig config.Config, issues config.ForgeIssues) string {
	if issues.Pipeline != "" {
		return issues.Pipeline
	}
	return tsuneConfig.Server.EffectiveDefaultPipeline()
}

// The GitHub App's tokens last an hour. A local runner gets a new token before
// each step, so a step must not be longer than an hour, but a run can be. A
// Kubernetes run keeps its first token, and its connector refuses a longer run.
func loadApp(ctx context.Context, tsuneConfig config.Config, loaded *factory.Factory) (*githubapp.App, [32]byte, error) {
	settings := tsuneConfig.GitHub.App
	if settings == nil {
		return nil, [32]byte{}, nil
	}
	if len(tsuneConfig.Forges) == 0 {
		for _, name := range slices.Sorted(maps.Keys(loaded.Pipelines)) {
			if err := stepsFitInAToken(name, loaded.Pipelines[name], tsuneConfig.Server.RunDeadline()); err != nil {
				return nil, [32]byte{}, err
			}
		}
	}
	return githubapp.Load(ctx, settings.ID, githubapp.KeySource{
		File:      settings.PrivateKeyFile,
		Command:   settings.PrivateKeyCommand,
		Directory: filepath.Dir(tsuneConfig.Path()),
	})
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

// Handler answers what a process of this role answers.
func (s *Server) Handler(role Role) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	if role != RoleScheduler {
		s.mountAPI(mux, role)
	}
	if role == RoleAll || role == RoleAPI {
		mux.HandleFunc("GET /auth/github/start", s.githubOAuthStart)
		mux.HandleFunc("GET /auth/github/callback", s.githubOAuthCallback)
		s.mountRunnerProtocol(mux)
		mux.HandleFunc(forgeReadRoute, s.readForge)
		mux.Handle("/", http.FileServerFS(web.Files()))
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

// No browser or proxy may cache such an answer.
func answersACaller(path string) bool {
	return strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/auth/") || strings.HasPrefix(path, forgeReadRoute)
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
	var certificates []tls.Certificate
	if cfg.Server.TLSCert != "" {
		certificate, err := tls.LoadX509KeyPair(cfg.Server.TLSCert, cfg.Server.TLSKey)
		if err != nil {
			return fmt.Errorf("load server.tls_cert and server.tls_key: %w", err)
		}
		certificates = append(certificates, certificate)
	}
	listeners, err := listen(cfg.Server.Listen, s.outside.holdsLoopback)
	if err != nil {
		return err
	}
	defer closeAll(listeners)
	stopMetrics, err := s.serveMetrics(ctx, cfg.Telemetry, s.outside.metricsListening)
	if err != nil {
		return err
	}
	if onListening != nil {
		onListening(listeners[0].Addr())
	}
	httpServer := &http.Server{
		Handler:           s.Handler(role),
		ReadHeaderTimeout: httpReadHeaderTimeout,
		ReadTimeout:       httpReadTimeout,
		WriteTimeout:      httpWriteTimeout,
		IdleTimeout:       httpIdleTimeout,
		Protocols:         serverProtocols(),
		TLSConfig:         &tls.Config{Certificates: certificates},
	}
	// Shutdown waits for every handler, and a stream never ends on its own.
	httpServer.RegisterOnShutdown(s.feed.close)
	served := make(chan error, len(listeners))
	for _, listener := range listeners {
		go func() {
			if len(certificates) > 0 {
				served <- httpServer.ServeTLS(listener, "", "")
				return
			}
			served <- httpServer.Serve(listener)
		}()
	}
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
				for _, warning := range s.projects.homeWarnings(bgCtx) {
					fmt.Fprintf(s.log, "tsune: warning: %s\n", warning)
				}
			}()
			defer func() { <-checked }()
			lease := s.outside.intervals.Lease
			leadership{leases: s.leases, config: leaderConfig{renewInterval: lease, acquireInterval: lease}, now: s.now, log: s.log, work: s.runBackgroundWorkers}.run(bgCtx, drainCtx)
		}
	}()

	select {
	case err = <-served:
		closeAll(listeners)
	case <-ctx.Done():
		stopBG()
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), httpShutdownTimeout)
		defer cancel()
		err = httpServer.Shutdown(shutdown)
		for range listeners {
			err = errors.Join(err, <-served)
		}
	}
	stopBG()
	drainTimer := time.AfterFunc(backgroundShutdownTimeout, cancelDrain)
	defer drainTimer.Stop()
	<-bgDone
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return errors.Join(err, stopMetrics())
}

func listen(address string, holdLoopback bool) ([]net.Listener, error) {
	first, err := net.Listen("tcp", address)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", address, err)
	}
	bound, ok := first.Addr().(*net.TCPAddr)
	if !holdLoopback || !ok || !bound.IP.IsUnspecified() {
		return []net.Listener{first}, nil
	}
	loopback := net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: bound.Port}
	second, err := net.Listen("tcp", loopback.String())
	if err != nil {
		first.Close()
		return nil, fmt.Errorf("listen on %s, which commands on this machine use: %w", loopback.String(), err)
	}
	return []net.Listener{first, second}, nil
}

func closeAll(listeners []net.Listener) {
	for _, listener := range listeners {
		_ = listener.Close()
	}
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
			fmt.Fprintf(s.log, "tsune: retention failed: %v\n", err)
		}
		return
	}
	if expired.Total() > 0 && s.log != nil {
		fmt.Fprintf(s.log, "tsune: applied retention (compacted runs=%d events=%d patches=%d progress=%d checkpoints=%d)\n",
			expired.CompactedRuns, expired.ActivityEvents, expired.Patches, expired.Progress, expired.Checkpoints)
	}
}

func (s *Server) pruneFactorySnapshots(ctx context.Context) {
	if s.engine == nil {
		return
	}
	deleted, err := s.engine.PruneSnapshots(ctx)
	if err != nil {
		if ctx.Err() == nil && s.log != nil {
			fmt.Fprintf(s.log, "tsune: factory snapshot prune failed: %v\n", err)
		}
		return
	}
	if deleted > 0 && s.log != nil {
		fmt.Fprintf(s.log, "tsune: pruned %d unused factory snapshots\n", deleted)
	}
}

func (s *Server) runRetention(ctx context.Context) {
	if s.store == nil {
		return
	}
	interval := s.outside.intervals.Retention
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
