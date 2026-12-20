package e2e

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	lessonstore "github.com/LeonBerner/jidoka/internal/lessons/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// apiReplicasEnv, set to a number, runs the control plane of every system that
// startWith builds as a scheduler and that many API processes on PostgreSQL.
// The processes sit behind a load balancer that sends each request to the next
// API process. CI runs the suite so, which proves the API tier keeps no state
// of its own.
const apiReplicasEnv = "JIDOKA_E2E_API_REPLICAS"

// apiReplicas returns 0 for one process that runs every role on SQLite.
func apiReplicas(t *testing.T) int {
	t.Helper()
	value := os.Getenv(apiReplicasEnv)
	if value == "" {
		return 0
	}
	replicas, err := strconv.Atoi(value)
	if err != nil || replicas < 1 {
		t.Fatalf("%s = %q, want a number above 0", apiReplicasEnv, value)
	}
	return replicas
}

// The first role runs the leader's work.
func planeRoles(t *testing.T) []controlplane.Role {
	t.Helper()
	replicas := apiReplicas(t)
	if replicas == 0 {
		return []controlplane.Role{controlplane.RoleAll}
	}
	t.Setenv(config.DatabaseURLEnv, freshPostgresDatabase(t, databasetest.RequirePostgres(t)))
	roles := []controlplane.Role{controlplane.RoleScheduler}
	for range replicas {
		roles = append(roles, controlplane.RoleAPI)
	}
	return roles
}

// process is one control plane process of a system. It is a server of one
// role, on a database handle and stores of its own, as a process of its own
// has.
type process struct {
	role controlplane.Role
	// interval is how often it checks schedules, trackers and pull requests,
	// and gives live jobs a workflow. Zero keeps the production defaults.
	interval time.Duration
	// address is where it listens. A restart listens there again.
	address string
	db      *database.DB
	jobs    *jobstore.Store
	runs    *runstore.Store
	people  *identity.Store
	stop    context.CancelFunc
	done    chan error
}

// start opens the process's database and serves its role until ctx ends or
// halt stops it, and returns once it listens.
func (p *process) start(t *testing.T, ctx context.Context, jidokaConfig config.Config, loaded *factory.Factory, log io.Writer) {
	t.Helper()
	db, err := database.Open(jidokaConfig.Server.Database)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := db.Channel(ctx, "changes")
	if err != nil {
		t.Fatal(err)
	}
	runStore := runstore.New(db)
	store := jobstore.New(db, runStore)
	runners := fleet.New(db, runStore)
	people := identity.New(db, runners)
	jidokaConfig.Server.Listen = p.address
	// A restart listens at the address it had. The system chose the port for it, so another
	// process's connection can hold the port for a moment while the process is down. The
	// start tries again for a while before it gives up.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		server, err := controlplane.New(jidokaConfig, controlplane.Stores{Workflows: jidokaConfig.Server.Database, Jobs: store, Runs: runStore, Leases: database.NewLeases(db), Changes: changes, Identity: people, Fleet: runners, Factory: factory.NewStore(db, store), Lessons: lessonstore.New(db)}, loaded, "test", log)
		if err != nil {
			t.Fatal(err)
		}
		if p.interval > 0 {
			server.SetPollInterval(p.interval)
			server.SetPRInterval(p.interval)
		}
		serving, stop := context.WithCancel(ctx)
		listening := make(chan net.Addr, 1)
		done := make(chan error, 1)
		go func() { done <- server.Serve(serving, p.role, func(address net.Addr) { listening <- address }) }()
		select {
		case address := <-listening:
			p.address = address.String()
			p.db, p.jobs, p.runs, p.people, p.stop, p.done = db, store, runStore, people, stop, done
			return
		case err := <-done:
			stop()
			if errors.Is(err, syscall.EADDRINUSE) && time.Now().Before(deadline) {
				continue
			}
			t.Fatalf("the %s process did not start: %v", p.role, err)
		}
	}
}

// halt does nothing to a stopped process.
func (p *process) halt() error {
	if p.done == nil {
		return nil
	}
	p.stop()
	err := <-p.done
	p.done = nil
	if closeErr := p.db.Close(); err == nil {
		err = closeErr
	}
	return err
}

// loadBalance serves at a new address of its own and returns that address. It
// sends each request to the next of backends in turn, as a load balancer in
// front of a tier of replicas does. It speaks HTTP/2 without TLS on both sides,
// so the runner's stream goes through it as it does through a real one.
func loadBalance(t *testing.T, backends []string) string {
	t.Helper()
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	var upstream http.Protocols
	upstream.SetUnencryptedHTTP2(true)
	var next atomic.Uint64
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			backend := backends[(next.Add(1)-1)%uint64(len(backends))]
			r.SetURL(&url.URL{Scheme: "http", Host: backend})
			r.Out.Host = r.In.Host
		},
		FlushInterval: -1,
		Transport:     &http.Transport{Protocols: &upstream},
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: proxy, Protocols: &protocols, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return listener.Addr().String()
}

// testInterval is how often the processes of a scenario check schedules,
// trackers and pull requests, so a scenario does not wait a minute between looks.
const testInterval = 20 * time.Millisecond

// servePlane starts a process for each role. Each process checks every
// interval or, when interval is zero, as often as production does. When there
// is more than one process, servePlane also starts a load balancer in front of
// the API processes. It returns the processes, and the address that people and
// runners reach the control plane at.
func servePlane(t *testing.T, ctx context.Context, roles []controlplane.Role, interval time.Duration, jidokaConfig config.Config, loaded *factory.Factory, log io.Writer) ([]*process, string) {
	t.Helper()
	seedDatabase(t, jidokaConfig.Server.Database)
	processes := make([]*process, len(roles))
	for i, role := range roles {
		processes[i] = &process{role: role, interval: interval, address: "127.0.0.1:0"}
		processes[i].start(t, ctx, jidokaConfig, loaded, log)
	}
	if len(processes) == 1 {
		return processes, processes[0].address
	}
	return processes, loadBalance(t, apiAddresses(processes))
}

// installed is a SQLite database that a control plane ran on once: Jidoka's
// tables and DBOS's are there.
var installed = databasetest.NewTemplate(func(path string) error {
	db, err := database.Open(path)
	if err != nil {
		return err
	}
	durable, err := engine.NewDurable(engine.New(engine.Options{}), path)
	if err != nil {
		return errors.Join(err, db.Close())
	}
	return errors.Join(durable.Close(), db.Close())
})

// seedDatabase starts a system on SQLite from a copy of installed, so it skips
// the migrations a new database needs. The crash tests start theirs on a new
// one, as jidoka start does.
func seedDatabase(t *testing.T, database string) {
	t.Helper()
	if config.IsPostgresURL(database) {
		return
	}
	if _, err := os.Stat(database); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the system's database %s exists already: %v", database, err)
	}
	installed.Copy(t, database)
}

// apiAddresses are the addresses of the API processes, every process after the
// first, which runs the leader's work.
func apiAddresses(processes []*process) []string {
	var addresses []string
	for _, p := range processes[1:] {
		addresses = append(addresses, p.address)
	}
	return addresses
}
