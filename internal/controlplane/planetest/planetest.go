// Package planetest starts a control plane for a test, and reaches it only as
// people, agents and runners do.
package planetest

import (
	"context"
	"net"
	"net/http/httptest"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/identity"
)

const (
	Version    = "v1.2.3"
	Handle     = "jidoka-bot"
	Repository = "owner/repo"
	// OperatorName names the token of Plane.Operator.
	OperatorName = "operator"

	patience = 20 * time.Second
)

// Options change what Start starts. The zero value is a control plane with
// Repository connected and the pipeline "default", which has one step.
type Options struct {
	Config  func(*config.Config)
	Factory *factory.Factory
	// Forges answer for their hosts in place of the fake gh and of what the
	// config names.
	Forges forge.Forges
	// GitHubAPI answers in place of github.com and api.github.com, which the
	// fake gh does not.
	GitHubAPI *GitHubAPI
	// LinearURL answers in place of api.linear.app.
	LinearURL string
	Clock     *Clock
	Intervals controlplane.Intervals
	// SQLite is for a test of what SQLite does, also when the tests run on
	// PostgreSQL.
	SQLite bool
}

type Plane struct {
	URL string
	// MetricsURL is empty unless the config sets an address for the metrics.
	MetricsURL string
	// Operator calls with an operator token of the host, which may do everything.
	Operator *Client
	GitHub   *fakegh.GitHub
	Log      *Log
	Server   *controlplane.Server
	// Stores are for what no caller can set up. Prefer a client.
	Stores controlplane.Stores

	metrics chan net.Addr
	clock   *Clock
	stop    func() error
}

// Start serves until the test ends.
func Start(t testing.TB, options Options) *Plane {
	t.Helper()
	hurryWorkflows()
	p := &Plane{GitHub: fakegh.Install(t, Handle), Log: &Log{}, Stores: openStores(t, options.SQLite)}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("the log of the control plane:\n%s", p.Log)
		}
	})
	if options.Clock != nil {
		setClock(p.Stores, options.Clock.Now)
	}
	p.clock = options.Clock
	p.Server = p.newServer(t, options)
	p.serve(t)
	secret, err := p.Stores.Identity.CreateToken(t.Context(), OperatorName, identity.RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	p.Operator = p.WithToken(secret)
	return p
}

// Beside answers calls on the same database with other options, and does no work
// of its own.
func (p *Plane) Beside(t testing.TB, options Options) *Plane {
	t.Helper()
	return p.another(t, options).As(t, controlplane.RoleAll)
}

// Standby starts a second control plane on the same database, which does the
// work of the leader once the first one stops.
func (p *Plane) Standby(t testing.TB, options Options) *Plane {
	t.Helper()
	other := p.another(t, options)
	other.serve(t)
	other.Operator = other.WithToken(p.Operator.Token)
	return other
}

func (p *Plane) another(t testing.TB, options Options) *Plane {
	t.Helper()
	other := &Plane{GitHub: p.GitHub, Log: p.Log, Stores: StoresOn(p.Stores.Database, p.Stores.Workflows), Operator: p.Operator, clock: options.Clock, stop: p.stop}
	if options.Clock != nil {
		setClock(other.Stores, options.Clock.Now)
	}
	other.Server = other.newServer(t, options)
	return other
}

// As answers calls as a process of one role does.
func (p *Plane) As(t testing.TB, role controlplane.Role) *Plane {
	t.Helper()
	other := *p
	web := httptest.NewServer(p.Server.Handler(role))
	t.Cleanup(web.Close)
	other.URL = web.URL
	other.Operator = other.WithToken(p.Operator.Token)
	return &other
}

func (p *Plane) newServer(t testing.TB, options Options) *controlplane.Server {
	t.Helper()
	settings := Config()
	if options.Config != nil {
		options.Config(&settings)
	}
	loaded := options.Factory
	if loaded == nil {
		loaded = Steps(runnerv1.Step{Name: "work", Run: "true"})
	}
	p.metrics = make(chan net.Addr, 1)
	seams := []controlplane.Option{
		controlplane.WithIntervals(options.Intervals),
		controlplane.WithMetricsListening(func(address net.Addr) { p.metrics <- address }),
	}
	for host, answers := range options.Forges {
		seams = append(seams, controlplane.WithForge(host, answers))
	}
	if options.GitHubAPI != nil {
		seams = append(seams, controlplane.WithGitHubAddress(options.GitHubAPI.URL, options.GitHubAPI.URL))
	}
	if options.LinearURL != "" {
		seams = append(seams, controlplane.WithLinearAddress(options.LinearURL))
	}
	if options.Clock != nil {
		seams = append(seams, controlplane.WithClock(options.Clock.Now))
	}
	server, err := controlplane.New(settings, p.Stores, loaded, Version, p.Log, seams...)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

// Config is what Start serves when Options.Config changes nothing.
func Config() config.Config {
	var settings config.Config
	settings.Server.Listen = "127.0.0.1:0"
	settings.Server.DefaultPipeline = "default"
	settings.GitHub.Handle = Handle
	settings.GitHub.Repositories = []string{Repository}
	settings.Projects = map[string]factory.ProjectSettings{Repository: {AutoMerge: true}}
	return settings
}

// Steps is a factory whose one pipeline, "default", has these steps.
func Steps(steps ...runnerv1.Step) *factory.Factory {
	return Pipelines(factory.Pipeline{Name: "default", Steps: steps})
}

func Pipelines(pipelines ...factory.Pipeline) *factory.Factory {
	loaded := &factory.Factory{Pipelines: map[string]factory.Pipeline{}, Files: map[string]string{}}
	for _, pipeline := range pipelines {
		loaded.Pipelines[pipeline.Name] = pipeline
	}
	return loaded
}

func (p *Plane) serve(t testing.TB) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	listening, served := make(chan net.Addr, 1), make(chan error, 1)
	go func() {
		served <- p.Server.Serve(ctx, controlplane.RoleAll, func(address net.Addr) { listening <- address })
	}()
	p.stop = func() error {
		cancel()
		err := <-served
		served <- nil
		return err
	}
	t.Cleanup(func() {
		if err := p.Stop(); err != nil {
			t.Errorf("the control plane stopped with %v", err)
		}
	})
	select {
	case address := <-listening:
		p.URL = "http://" + address.String()
		select {
		case address := <-p.metrics:
			p.MetricsURL = "http://" + address.String()
		default:
		}
	case err := <-served:
		served <- nil
		t.Fatalf("the control plane did not start: %v", err)
	}
}

// TakeLease makes this control plane lose the lead, as when another process
// takes it. Its clock moves on past the lease. The metric jidoka_leader says when
// its work ended.
func (p *Plane) TakeLease(t testing.TB) (release func()) {
	t.Helper()
	const lease, holder = "control-plane", "elsewhere"
	eventually(t, "the lease of the leader", func() bool {
		p.clock.Advance(time.Minute)
		taken, err := p.Stores.Leases.AcquireOrRenew(t.Context(), lease, holder, 365*24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return taken
	})
	return func() {
		if err := p.Stores.Leases.Release(t.Context(), lease, holder); err != nil {
			t.Fatal(err)
		}
	}
}

// Stop ends the control plane as a shutdown does, and waits for it.
func (p *Plane) Stop() error { return p.stop() }

func eventually(t testing.TB, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(patience); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited %s for %s", patience, what)
		}
	}
}
