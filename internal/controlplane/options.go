package controlplane

import (
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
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

func WithIntervals(intervals Intervals) Option {
	return func(o *outside) { o.intervals = intervals }
}

func newOutside(options []Option) outside {
	o := outside{now: time.Now, forges: forge.Forges{}}
	for _, option := range options {
		option(&o)
	}
	if o.intervals.Runners <= 0 {
		o.intervals.Runners = defaultRunnerBackstop
	}
	return o
}

func (o outside) forgesFor(app *githubapp.App, configured []config.Forge) forge.Forges {
	forges := newForges(app, configured)
	for host, answers := range o.forges {
		forges[host] = answers
	}
	return forges
}
