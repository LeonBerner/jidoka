package controlplane

import (
	"context"
	"fmt"
	"io"
	"slices"
	"sync/atomic"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/factory/live"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
)

// serverState never changes after current has it. A reload makes a new one.
type serverState struct {
	live          *live.Settings
	config        config.Config
	app           githubApp
	appKeyHash    [32]byte
	linear        *sources.Poller
	githubIssues  *sources.Poller
	forgejoIssues []*sources.Poller
}

func (s *serverState) pollers() []*sources.Poller {
	return slices.Concat(pollerList(s.linear), pollerList(s.githubIssues), s.forgejoIssues)
}

// current holds the one pointer that a reload changes.
type current struct {
	state atomic.Pointer[serverState]
}

func (c *current) Settings() *live.Settings { return c.state.Load().live }

func (c *current) set(next *serverState) {
	next.live.Trackers = nil
	for _, poller := range next.pollers() {
		next.live.Trackers = append(next.live.Trackers, poller.Tracker)
	}
	c.state.Store(next)
}

// stateMaker checks config.yaml and the factory together, for a start and for a reload.
type stateMaker struct {
	outside outside
	calls   calls
	access  *access.Checker
	intake  *sources.Intake
	store   *jobstore.Store
	saved   *factory.Store
	log     io.Writer
}

func (m stateMaker) make(ctx context.Context, cfg config.Config, loaded *factory.Factory) (*serverState, error) {
	app, appKeyHash, err := m.outside.loadApp(ctx, cfg, loaded)
	if err != nil {
		return nil, err
	}
	next := &serverState{
		config:     cfg,
		appKeyHash: appKeyHash,
		live: &live.Settings{
			Factory:         loaded,
			DefaultPipeline: cfg.Server.EffectiveDefaultPipeline(),
			RunTimeout:      cfg.Server.RunDeadline(),
			QueueTimeout:    cfg.Server.QueueDeadline(),
			Handle:          cfg.GitHub.Handle,
			StewardRetries:  cfg.GitHub.StewardRetryLimit(),
			Forges:          m.calls.measureForges(m.outside.forgesFor(app, cfg.Forges)),
			Projects:        factory.ListedProjects(cfg.Repositories(), cfg.Projects),
		},
	}
	if app != nil {
		next.app = app
	}
	projects, err := next.live.AllProjects(ctx, m.saved)
	if err != nil {
		return nil, fmt.Errorf("list connected repositories: %w", err)
	}
	if err := projects.CheckHomes(); err != nil {
		return nil, fmt.Errorf("config.yaml does not fit the home repositories set in Settings: %w", err)
	}
	if next.linear, err = m.outside.linearPoller(cfg, loaded, projects, m.intake, m.store, m.log); err != nil {
		return nil, err
	}
	if next.githubIssues, err = githubIssuesPoller(cfg, loaded, app, m.access, m.intake, m.store, m.log); err != nil {
		return nil, err
	}
	if next.forgejoIssues, err = forgejoIssuesPollers(cfg, loaded, m.access, m.intake, m.store, m.log); err != nil {
		return nil, err
	}
	if interval := m.outside.intervals.Sources; interval > 0 {
		for _, poller := range next.pollers() {
			poller.Interval = interval
		}
	}
	m.calls.measurePollers(next.pollers())
	return next, nil
}
