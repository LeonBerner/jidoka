// Package controlplane serves the HTTP API and owns the ticket engine.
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
	"mime"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgejo"
	githubforge "github.com/LeonBerner/jidoka/internal/forge/github"
	"github.com/LeonBerner/jidoka/internal/githubapp"
	"github.com/LeonBerner/jidoka/internal/sources"
	"github.com/LeonBerner/jidoka/internal/tickets"
)

//go:embed all:web/dist
var webAssets embed.FS

const (
	maxRequestBytes               = 1 << 20
	httpShutdownTimeout           = 6 * time.Second
	backgroundShutdownTimeout     = 2 * time.Second
	webhookShutdownTimeout        = 2 * time.Second
	httpReadHeaderTimeout         = 5 * time.Second
	httpReadTimeout               = 30 * time.Second
	httpWriteTimeout              = 120 * time.Second
	httpIdleTimeout               = 60 * time.Second
	defaultRetentionPruneInterval = time.Hour
)

// Server is the one control plane of a deployment. It never starts an agent.
type Server struct {
	mu       sync.RWMutex
	reloadMu sync.Mutex
	config   config.Config
	store    *tickets.Store
	engine   *engine.Engine
	intake   *sources.Intake
	schedule *sources.Schedule
	version  string
	log      io.Writer
	// linear takes work from Linear, when it is on.
	linear        *sources.Poller
	linearChanged chan struct{}
	// githubIssues takes work from GitHub Issues, when it is on.
	githubIssues        *sources.Poller
	githubIssuesChanged chan struct{}
	// forgejoIssues take work from each Forgejo whose issues are on.
	forgejoIssues        []*sources.Poller
	forgejoIssuesChanged chan struct{}
	now                  func() time.Time
	presets              []presetView
	factory              *factory.Factory
	// app is the GitHub App, or nil when there is none.
	app                    githubApp
	appKeyHash             [32]byte
	forges                 forge.Forges
	csrf                   *http.CrossOriginProtection
	authLimiter            *ipRateLimiter
	auditLog               *auditLogger
	githubOAuthBase        string
	githubAPIBase          string
	oauthHTTPClient        *http.Client
	githubCache            githubLookupCache
	githubSem              chan struct{}
	leaderCfg              leaderConfig
	bgWorkers              func(context.Context)
	retentionPruneInterval time.Duration
	webhookShutdownTimeout time.Duration
}

type serverState struct {
	config        config.Config
	factory       *factory.Factory
	presets       []presetView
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
		presets:       s.presets,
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

// one is a poller that may be nil as a list of pollers.
func one(poller *sources.Poller) []*sources.Poller {
	if poller == nil {
		return nil
	}
	return []*sources.Poller{poller}
}

func (s *Server) runLinear(ctx context.Context) {
	s.runPollers(ctx, func() []*sources.Poller { return one(s.state().linear) }, s.linearChanged)
}

func (s *Server) runGitHubIssues(ctx context.Context) {
	s.runPollers(ctx, func() []*sources.Poller { return one(s.state().githubIssues) }, s.githubIssuesChanged)
}

func (s *Server) runForgejoIssues(ctx context.Context) {
	s.runPollers(ctx, func() []*sources.Poller { return s.state().forgejoIssues }, s.forgejoIssuesChanged)
}

func New(jidokaConfig config.Config, store *tickets.Store, loaded *factory.Factory, version string, log io.Writer) (*Server, error) {
	if jidokaConfig.GitHub.Handle == "" {
		return nil, errors.New("github.handle is required")
	}
	if err := validateAuthStartup(jidokaConfig); err != nil {
		return nil, err
	}
	if err := loaded.Validate(jidokaConfig.Server.EffectiveDefaultPipeline(), jidokaConfig.Repositories()); err != nil {
		return nil, err
	}
	app, appKeyHash, err := loadAppWithHash(jidokaConfig, loaded)
	if err != nil {
		return nil, err
	}
	forges := newForges(app, jidokaConfig.Forges)
	var notifier engine.Notifier
	if jidokaConfig.Notify.Webhook != "" {
		notifier = engine.NewWebhookNotifier(jidokaConfig.Notify.Webhook, jidokaConfig.Server.PublicURL, log)
	}
	intake := &sources.Intake{
		Forges:        forges,
		Store:         store,
		DefaultPreset: jidokaConfig.Server.EffectiveDefaultPipeline(),
		Repositories:  jidokaConfig.Repositories(),
		Presets:       loaded.Preset,
	}
	ticketEngine := engine.New(engine.Options{
		Store:          store,
		Factory:        loaded,
		RunTimeout:     jidokaConfig.Server.RunDeadline(),
		Handle:         jidokaConfig.GitHub.Handle,
		AutoMerge:      jidokaConfig.GitHub.AutoMerges(),
		StewardRetries: jidokaConfig.GitHub.StewardRetryLimit(),
		Forges:         forges,
		Notify:         notifier,
		Trigger: func(ctx context.Context, req engine.TriggerRequest) (tickets.Ticket, bool, error) {
			tk, created, err := intake.Trigger(ctx, sources.TriggerRequest{
				Key:            req.Key,
				Preset:         req.Preset,
				Repo:           req.Repo,
				Prompt:         req.Prompt,
				Vars:           req.Vars,
				ParentTicketID: req.ParentTicketID,
				MergeSHA:       req.MergeSHA,
				SourceURL:      req.SourceURL,
				By:             req.By,
			})
			if errors.Is(err, sources.ErrInvalidRequest) {
				return tk, created, fmt.Errorf("%w: %w", engine.ErrPermanentTrigger, err)
			}
			return tk, created, err
		},
		PublicURL: jidokaConfig.Server.PublicURL,
		Log:       log,
	})
	linear, err := linearPoller(context.Background(), jidokaConfig, loaded, intake, forges, store, log)
	if err != nil {
		return nil, err
	}
	ghIssues, err := githubIssuesPoller(jidokaConfig, loaded, app, intake, forges, store, log)
	if err != nil {
		return nil, err
	}
	forgejoIssues, err := forgejoIssuesPollers(jidokaConfig, loaded, intake, forges, store, log)
	if err != nil {
		return nil, err
	}
	schedule := sources.NewSchedule(store, loaded.Automations, log)
	schedule.Intake = intake
	server := &Server{
		linear:               linear,
		linearChanged:        make(chan struct{}, 1),
		githubIssues:         ghIssues,
		githubIssuesChanged:  make(chan struct{}, 1),
		forgejoIssues:        forgejoIssues,
		forgejoIssuesChanged: make(chan struct{}, 1),
		now:                  time.Now,
		config:               jidokaConfig,
		store:                store,
		engine:               ticketEngine,
		forges:               forges,
		intake:               intake,
		schedule:             schedule,
		version:              version,
		presets:              presetViews(loaded),
		factory:              loaded,
		appKeyHash:           appKeyHash,
		log:                  log,
		csrf:                 http.NewCrossOriginProtection(),
		authLimiter:          newIPRateLimiter(authRateLimitMaxEntries, authRateLimitPerSec, authRateLimitBurst, time.Now),
		auditLog:             newAuditLogger(log),
		githubOAuthBase:      defaultGitHubOAuthBase,
		githubAPIBase:        defaultGitHubAPIBase,
		oauthHTTPClient:      &http.Client{Timeout: 10 * time.Second},
		githubSem:            make(chan struct{}, maxConcurrentGitHubLookups),
	}
	if app != nil {
		server.app = app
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
	if store != nil && publicAuthActive(jidokaConfig) {
		if hasLegacy, err := store.HasActiveRoleAllToken(context.Background()); err == nil && hasLegacy {
			fmt.Fprintf(log, "jidoka: warning: active legacy role-less token(s) exist and will be rejected on this public deployment; replace them with typed operator or --runner tokens\n")
		}
	}
	return server, nil
}

// validateAuthStartup enforces fail-closed public deployment guardrails:
//   - Non-loopback server.public_url requires auth.github.enabled: true unless
//     auth.allow_token_only_public: true is explicitly set.
//   - auth.github.enabled: true requires server.public_url and OAuth env secrets.
func validateAuthStartup(cfg config.Config) error {
	if svc := strings.TrimSpace(os.Getenv("K_SERVICE")); svc != "" {
		if !config.IsPostgresURL(cfg.Server.Database) {
			return fmt.Errorf("refusing to start on Cloud Run (K_SERVICE=%q) with SQLite database; set %s to a PostgreSQL connection URL", svc, config.DatabaseURLEnv)
		}
		if cfg.Server.PublicURL == "" && !cfg.Auth.AllowTokenOnlyPublic {
			return fmt.Errorf("refusing to start on Cloud Run (K_SERVICE=%q) without server.public_url (set server.public_url or auth.allow_token_only_public: true)", svc)
		}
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
	return nil
}

// linearPoller checks the Linear section against the factory and the
// connected repositories, so a mistake stops startup instead of dropping work.
// A connected repository is one in github.repositories or one added in
// Settings → Projects.
func linearPoller(ctx context.Context, jidokaConfig config.Config, loaded *factory.Factory, intake *sources.Intake, forges forge.Forges, store *tickets.Store, log io.Writer) (*sources.Poller, error) {
	linear := jidokaConfig.Linear
	if !linear.Enabled() {
		return nil, nil
	}
	if err := linear.CheckCredentials(); err != nil {
		return nil, err
	}
	preset := linear.EffectivePipeline()
	if preset == "" {
		preset = jidokaConfig.Server.EffectiveDefaultPipeline()
	}
	loadedPreset, ok := loaded.Preset(preset)
	if !ok {
		return nil, fmt.Errorf("linear.pipeline %q is not in the factory", preset)
	}
	if required := loadedPreset.RequiredInputs(); len(required) > 0 {
		return nil, fmt.Errorf("linear.pipeline %q declares required inputs (%s) and cannot be used with Linear", preset, strings.Join(required, ", "))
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
		Rules:          sources.TrackerRules{AllowedUsers: linear.AllowedUsers, Preset: preset, Projects: linear.Projects, Teams: linear.Teams},
		Intake:         intake,
		Store:          store,
		Interval:       linear.Poll,
		MaxJobsPerHour: linear.MaxJobsPerHour,
		PublicURL:      jidokaConfig.Server.PublicURL,
		Forges:         forges,
		Log:            log,
	}, nil
}

// githubIssuesPoller validates the github_issues section against the factory
// and github.repositories, and builds a sources.Poller backed by either the
// GitHub App installation token or GH_TOKEN.
func githubIssuesPoller(jidokaConfig config.Config, loaded *factory.Factory, app *githubapp.App, intake *sources.Intake, forges forge.Forges, store *tickets.Store, log io.Writer) (*sources.Poller, error) {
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
	preset := ghIssues.EffectivePipeline()
	if preset == "" {
		preset = jidokaConfig.Server.EffectiveDefaultPipeline()
	}
	loadedPreset, ok := loaded.Preset(preset)
	if !ok {
		return nil, fmt.Errorf("github_issues.pipeline %q is not in the factory", preset)
	}
	if required := loadedPreset.RequiredInputs(); len(required) > 0 {
		return nil, fmt.Errorf("github_issues.pipeline %q declares required inputs (%s) and cannot be used with GitHub Issues", preset, strings.Join(required, ", "))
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
	tracker := &sources.GitHubIssues{
		Token:           token,
		Repositories:    watched,
		Label:           ghIssues.EffectiveLabel(),
		InProgressLabel: ghIssues.InProgressLabel,
	}
	if app != nil {
		tracker.TokenFor = app.CachedToken
		tracker.Token = ""
	}
	return &sources.Poller{
		Tracker: tracker,
		Rules: sources.TrackerRules{
			AllowedUsers:         slices.Clone(ghIssues.AllowedUsers),
			CaseInsensitiveUsers: true,
			Preset:               preset,
			Repositories:         watched,
		},
		Intake:         intake,
		Store:          store,
		Interval:       ghIssues.PollInterval(),
		MaxJobsPerHour: ghIssues.EffectiveMaxJobsPerHour(),
		PublicURL:      jidokaConfig.Server.PublicURL,
		Forges:         forges,
		Log:            log,
	}, nil
}

// forgejoIssuesPollers checks the issues block of each Forgejo against the
// factory, and builds a poller for each Forgejo whose issues are on.
func forgejoIssuesPollers(jidokaConfig config.Config, loaded *factory.Factory, intake *sources.Intake, forges forge.Forges, store *tickets.Store, log io.Writer) ([]*sources.Poller, error) {
	var pollers []*sources.Poller
	for index, entry := range jidokaConfig.Forges {
		issues := entry.Issues
		if issues == nil {
			continue
		}
		preset := forgeIssuesPipeline(jidokaConfig, *issues)
		loadedPreset, ok := loaded.Preset(preset)
		if !ok {
			return nil, fmt.Errorf("forges[%d].issues.pipeline %q is not in the factory", index, preset)
		}
		if required := loadedPreset.RequiredInputs(); len(required) > 0 {
			return nil, fmt.Errorf("forges[%d].issues.pipeline %q declares required inputs (%s) and cannot be used with issues", index, preset, strings.Join(required, ", "))
		}
		tracker := forgejo.NewIssues(
			forgejo.Options{Host: entry.Host, APIURL: entry.APIURL, Token: entry.Token, Handle: entry.Handle},
			forgejo.IssueOptions{Repositories: slices.Clone(issues.Repositories), Label: issues.Label, InProgressLabel: issues.InProgressLabel},
		)
		pollers = append(pollers, &sources.Poller{
			Tracker: tracker,
			Rules: sources.TrackerRules{
				AllowedUsers:         slices.Clone(issues.AllowedUsers),
				CaseInsensitiveUsers: true,
				Preset:               preset,
				Repositories:         slices.Clone(issues.Repositories),
			},
			Intake:         intake,
			Store:          store,
			Interval:       issues.PollInterval(),
			MaxJobsPerHour: issues.MaxJobsPerHour,
			PublicURL:      jidokaConfig.Server.PublicURL,
			Forges:         forges,
			Log:            log,
		})
	}
	return pollers, nil
}

// forgeIssuesPipeline is the pipeline a forge's issues run: their own, or
// the server's default.
func forgeIssuesPipeline(jidokaConfig config.Config, issues config.ForgeIssues) string {
	if issues.Pipeline != "" {
		return issues.Pipeline
	}
	return jidokaConfig.Server.EffectiveDefaultPipeline()
}

// loadApp loads the GitHub App, when one is configured. Its tokens last an
// hour. A local runner asks for a new one before each step, so no step may be
// allowed longer than that; the run as a whole may be. A Kubernetes run keeps
// the token it started with, and its connector refuses a run longer than one
// token. A pipeline may run on any forge, so with other forges configured a
// long step is only refused when a GitHub run reaches it.
func loadApp(jidokaConfig config.Config, loaded *factory.Factory) (*githubapp.App, error) {
	settings := jidokaConfig.GitHub.App
	if settings == nil {
		return nil, nil
	}
	if len(jidokaConfig.Forges) > 0 {
		return githubapp.Load(settings.ID, settings.PrivateKeyFile)
	}
	for _, name := range slices.Sorted(maps.Keys(loaded.Presets)) {
		if err := stepsFitInAToken(name, loaded.Presets[name], jidokaConfig.Server.RunDeadline()); err != nil {
			return nil, err
		}
	}
	return githubapp.Load(settings.ID, settings.PrivateKeyFile)
}

// stepsFitInAToken reports the first step of a preset that could run longer
// than a GitHub App token lasts.
func stepsFitInAToken(name string, preset factory.Preset, runDeadline time.Duration) error {
	return preset.FitsInAToken(name, runDeadline, githubapp.TokenLifetime)
}

// newForges is the code hosts Jidoka works on: GitHub, through the GitHub App
// when one is configured, and each configured Forgejo.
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
	for _, poller := range append(append(one(s.linear), one(s.githubIssues)...), s.forgejoIssues...) {
		poller.Interval = interval
	}
}

// Handler returns the routes of the control plane.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /api/v1/auth/status", s.authStatus)
	mux.HandleFunc("GET /auth/github/start", s.githubOAuthStart)
	mux.HandleFunc("GET /auth/github/callback", s.githubOAuthCallback)
	mux.HandleFunc("POST /api/v1/invites/prepare", s.prepareInvite)
	mux.HandleFunc("/mcp", s.handleMCP)
	mux.HandleFunc("POST /api/v1/session", s.signIn)
	mux.HandleFunc("DELETE /api/v1/session", s.requireScope(tickets.ScopeRead, s.signOut))
	mux.HandleFunc("GET /api/v1/me", s.requireScope(tickets.ScopeRead, s.getMe))
	mux.HandleFunc("GET /api/v1/me/sessions", s.requireScope(tickets.ScopeRead, s.listMySessions))
	mux.HandleFunc("DELETE /api/v1/me/sessions/{id}", s.requireScope(tickets.ScopeRead, s.revokeMySession))
	mux.HandleFunc("POST /api/v1/tickets", s.requireScope(tickets.ScopeRun, s.createTicket))
	mux.HandleFunc("GET /api/v1/tickets", s.requireScope(tickets.ScopeRead, s.listTickets))
	mux.HandleFunc("GET /api/v1/tickets/{id}", s.requireScope(tickets.ScopeRead, s.getTicket))
	mux.HandleFunc("DELETE /api/v1/tickets/{id}", s.requireToken(s.deleteTicket))
	mux.HandleFunc("POST /api/v1/tickets/{id}/cancel", s.requireScope(tickets.ScopeRun, s.cancelTicket))
	mux.HandleFunc("POST /api/v1/tickets/{id}/rerun", s.requireScope(tickets.ScopeRun, s.rerunTicket))
	mux.HandleFunc("POST /api/v1/tickets/{id}/approve", s.requireScope(tickets.ScopeRun, s.approveTicket))
	mux.HandleFunc("POST /api/v1/tickets/{id}/deny", s.requireScope(tickets.ScopeRun, s.denyTicket))
	mux.HandleFunc("GET /api/v1/runs/{id}/events", s.requireScope(tickets.ScopeRead, s.runEvents))
	mux.HandleFunc("GET /api/v1/runs/{id}/patch", s.requireScope(tickets.ScopeRead, s.runPatch))
	mux.HandleFunc("GET /api/v1/ledger", s.requireScope(tickets.ScopeRead, s.ledger))
	mux.HandleFunc("GET /api/v1/usage", s.requireScope(tickets.ScopeRead, s.usage))
	mux.HandleFunc("GET /api/v1/stats", s.requireScope(tickets.ScopeRead, s.stats))
	mux.HandleFunc("POST /jidoka/run", s.requireScope(tickets.ScopeRun, s.runJob))
	mux.HandleFunc("GET /jidoka/jobs", s.requireScope(tickets.ScopeRead, s.listJobs))
	mux.HandleFunc("GET /jidoka/jobs/{id}", s.requireScope(tickets.ScopeRead, s.getJob))
	mux.HandleFunc("DELETE /jidoka/jobs/{id}", s.requireToken(s.deleteJob))
	mux.HandleFunc("POST /jidoka/jobs/{id}/cancel", s.requireScope(tickets.ScopeRun, s.cancelJob))
	mux.HandleFunc("POST /jidoka/jobs/{id}/rerun", s.requireScope(tickets.ScopeRun, s.rerunJob))
	mux.HandleFunc("POST /jidoka/jobs/{id}/approve", s.requireScope(tickets.ScopeRun, s.approveJob))
	mux.HandleFunc("POST /jidoka/jobs/{id}/deny", s.requireScope(tickets.ScopeRun, s.denyJob))
	mux.HandleFunc("POST /api/v1/runners/poll", s.requireRunner(s.poll))
	mux.HandleFunc("GET /api/v1/runners", s.requireScope(tickets.ScopeRead, s.listRunners))
	mux.HandleFunc("DELETE /api/v1/runners/{name}", s.requireToken(s.removeRunner))
	mux.HandleFunc("POST /api/v1/runs/{id}/heartbeat", s.requireRunner(s.heartbeat))
	mux.HandleFunc("POST /api/v1/runs/{id}/events", s.requireRunner(s.ingestEvents))
	mux.HandleFunc("POST /api/v1/runs/{id}/complete", s.requireRunner(s.complete))
	mux.HandleFunc("POST /api/v1/runs/{id}/github-token", s.requireRunner(s.runToken))
	mux.HandleFunc("GET /api/v1/repositories", s.requireScope(tickets.ScopeRead, s.listRepositories))
	mux.HandleFunc("GET /api/v1/setup", s.requireToken(s.getSetup))
	mux.HandleFunc("POST /api/v1/projects", s.requireToken(s.addProject))
	mux.HandleFunc("DELETE /api/v1/projects/{owner}/{name}", s.requireToken(s.removeProject))
	mux.HandleFunc("DELETE /api/v1/projects/{host}/{owner}/{name}", s.requireToken(s.removeProject))
	mux.HandleFunc("GET /api/v1/pipelines", s.requireScope(tickets.ScopeRead, s.listPresets))
	mux.HandleFunc("GET /api/v1/presets", s.requireScope(tickets.ScopeRead, s.listPresets))
	mux.HandleFunc("GET /api/v1/agents", s.requireScope(tickets.ScopeRead, s.listAgents))
	mux.HandleFunc("GET /api/v1/settings/github", s.requireToken(s.githubSettings))
	mux.HandleFunc("GET /api/v1/settings/linear", s.requireToken(s.linearSettings))
	mux.HandleFunc("GET /api/v1/tokens", s.requireToken(s.listTokens))
	mux.HandleFunc("POST /api/v1/tokens", s.requireToken(s.createToken))
	mux.HandleFunc("POST /api/v1/tokens/{name}/regenerate", s.requireToken(s.regenerateToken))
	mux.HandleFunc("DELETE /api/v1/tokens/{name}", s.requireToken(s.revokeToken))
	mux.HandleFunc("GET /api/v1/team/members", s.requireToken(s.listTeamMembers))
	mux.HandleFunc("PATCH /api/v1/team/members/{id}", s.requireToken(s.updateTeamMember))
	mux.HandleFunc("GET /api/v1/team/invites", s.requireToken(s.listTeamInvites))
	mux.HandleFunc("POST /api/v1/team/invites", s.requireToken(s.createTeamInvite))
	mux.HandleFunc("POST /api/v1/team/invites/{id}/regenerate", s.requireToken(s.regenerateTeamInvite))
	mux.HandleFunc("DELETE /api/v1/team/invites/{id}", s.requireToken(s.revokeTeamInvite))
	mux.HandleFunc("GET /api/v1/automations", s.requireScope(tickets.ScopeRead, s.listAutomations))
	mux.HandleFunc("POST /api/v1/automations", s.requireScope(tickets.ScopeRun, s.createAutomation))
	mux.HandleFunc("PUT /api/v1/automations/{name}", s.requireScope(tickets.ScopeRun, s.updateAutomation))
	mux.HandleFunc("DELETE /api/v1/automations/{name}", s.requireScope(tickets.ScopeRun, s.deleteAutomation))
	mux.HandleFunc("POST /api/v1/automations/{name}/run", s.requireScope(tickets.ScopeRun, s.runAutomation))
	mux.HandleFunc("POST /api/v1/reload", s.requireToken(s.reload))
	mux.Handle("/", http.FileServer(http.FS(mustSub(webAssets, "web/dist"))))
	var handler http.Handler = s.csrfMiddleware(mux)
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
		next.ServeHTTP(w, r)
	})
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	if isPublicNonLoopback(s.state().config.Server.PublicURL) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"version": s.version})
}

// Serve runs the API and the engine until ctx ends.
func (s *Server) Serve(ctx context.Context, onListening func(net.Addr)) error {
	cfg := s.state().config
	listener, err := net.Listen("tcp", cfg.Server.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Server.Listen, err)
	}
	defer listener.Close()
	if onListening != nil {
		onListening(listener.Addr())
	}
	httpServer := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: httpReadHeaderTimeout,
		ReadTimeout:       httpReadTimeout,
		WriteTimeout:      httpWriteTimeout,
		IdleTimeout:       httpIdleTimeout,
	}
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
		s.runLeaderSupervisorWithDrain(bgCtx, drainCtx)
	}()

	select {
	case err = <-served:
	case <-ctx.Done():
		// Parallel SIGTERM shutdown (Cloud Run 10s budget): cancel background
		// loops immediately while draining active HTTP requests (6s max).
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
	if s.engine != nil {
		webhookBudget := s.webhookShutdownTimeout
		if webhookBudget <= 0 {
			webhookBudget = webhookShutdownTimeout
		}
		webhookCtx, cancelWebhook := context.WithTimeout(context.Background(), webhookBudget)
		if waitErr := s.engine.WaitNotifications(webhookCtx); waitErr != nil && s.log != nil {
			fmt.Fprintf(s.log, "jidoka: timed out waiting for in-flight webhook notifications: %v\n", waitErr)
		}
		cancelWebhook()
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) runAuthPrune(ctx context.Context) {
	if s.store == nil {
		return
	}
	_ = s.store.PruneExpiredAuth(ctx)
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = s.store.PruneExpiredAuth(ctx)
		}
	}
}

func (s *Server) pruneRunBlobsOnce(ctx context.Context) {
	if s.store == nil {
		return
	}
	defer s.pruneFactorySnapshots(ctx)
	serverCfg := s.state().config.Server
	res, err := s.store.PruneRunBlobs(ctx, tickets.RetentionPolicy{
		BlobTTL:       serverCfg.BlobRetention(),
		CheckpointTTL: serverCfg.CheckpointRetention(),
	})
	if err != nil {
		if ctx.Err() == nil && s.log != nil {
			fmt.Fprintf(s.log, "jidoka: retention prune failed: %v\n", err)
		}
		return
	}
	if res.Total() > 0 && s.log != nil {
		fmt.Fprintf(s.log, "jidoka: pruned expired run blobs (events=%d patches=%d progress=%d checkpoints=%d)\n",
			res.ActivityEvents, res.Patches, res.Progress, res.Checkpoints)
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

func (s *Server) runRetentionPrune(ctx context.Context) {
	if s.store == nil {
		return
	}
	interval := s.retentionPruneInterval
	if interval <= 0 {
		interval = defaultRetentionPruneInterval
	}
	s.pruneRunBlobsOnce(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.pruneRunBlobsOnce(ctx)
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

func decodeJSON(w http.ResponseWriter, r *http.Request, limit int64, target any) bool {
	if !hasBearerHeader(r) {
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			writeError(w, http.StatusUnsupportedMediaType, errors.New("Content-Type must be application/json"))
			return false
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(r.Body).Decode(target); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return false
	}
	return true
}
