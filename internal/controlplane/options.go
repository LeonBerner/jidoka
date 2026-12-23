package controlplane

import (
	"context"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/githubapp"
)

// Option replaces a part of the outside world that New otherwise takes from
// the machine and the config.
type Option func(*outside)

type outside struct {
	now       func() time.Time
	forges    forge.Forges
	intervals Intervals
	githubWeb string
	githubAPI string
}

// Intervals are how often the leader looks for work, and how often an open
// connection of a runner does. A zero keeps the default.
type Intervals struct {
	PullRequests time.Duration
	Sources      time.Duration
	Runners      time.Duration
}

func WithClock(now func() time.Time) Option {
	return func(o *outside) { o.now = now }
}

// WithForge answers for host in place of the forge that the config names, also
// after a reload.
func WithForge(host string, answers forge.Forge) Option {
	return func(o *outside) { o.forges[host] = answers }
}

// WithGitHubAddress replaces github.com with web and api.github.com with api, for
// the sign-in, the lookup of accounts and the GitHub App.
func WithGitHubAddress(web, api string) Option {
	return func(o *outside) { o.githubWeb, o.githubAPI = web, api }
}

func WithIntervals(intervals Intervals) Option {
	return func(o *outside) { o.intervals = intervals }
}

func newOutside(options []Option) outside {
	o := outside{now: time.Now, forges: forge.Forges{}, githubWeb: defaultGitHubOAuthBase, githubAPI: defaultGitHubAPIBase}
	for _, option := range options {
		option(&o)
	}
	if o.intervals.Runners <= 0 {
		o.intervals.Runners = defaultRunnerBackstop
	}
	return o
}

func (o outside) loadApp(ctx context.Context, jidokaConfig config.Config, loaded *factory.Factory) (*githubapp.App, [32]byte, error) {
	app, keyHash, err := loadApp(ctx, jidokaConfig, loaded)
	if app != nil && o.githubAPI != defaultGitHubAPIBase {
		app.WithBaseURL(o.githubAPI, newGitHubClient())
	}
	return app, keyHash, err
}

func (o outside) forgesFor(app *githubapp.App, configured []config.Forge) forge.Forges {
	forges := newForges(app, configured)
	for host, answers := range o.forges {
		forges[host] = answers
	}
	return forges
}
