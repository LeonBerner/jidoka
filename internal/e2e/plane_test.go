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
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/database/dsn"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/identity"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

const apiReplicasEnv = "JIDOKA_E2E_API_REPLICAS"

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

type process struct {
	role     controlplane.Role
	interval time.Duration
	address  string
	db       *database.DB
	jobs     *jobstore.Store
	runs     *runstore.Store
	people   *identity.Store
	stop     context.CancelFunc
	done     chan error
}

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
	stores := planetest.StoresOn(db, jidokaConfig.Server.Database)
	stores.Changes = changes
	jidokaConfig.Server.Listen = p.address
	// A restart listens at the address it had. The system chose the port for it, so another
	// process's connection can hold the port for a moment while the process is down. The
	// start tries again for a while before it gives up.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		server, err := controlplane.New(jidokaConfig, stores, loaded, "test", log,
			controlplane.WithIntervals(controlplane.Intervals{PullRequests: p.interval, Sources: p.interval}))
		if err != nil {
			t.Fatal(err)
		}
		serving, stop := context.WithCancel(ctx)
		listening := make(chan net.Addr, 1)
		done := make(chan error, 1)
		go func() { done <- server.Serve(serving, p.role, func(address net.Addr) { listening <- address }) }()
		select {
		case address := <-listening:
			p.address = address.String()
			p.db, p.jobs, p.runs, p.people, p.stop, p.done = db, stores.Jobs, stores.Runs, stores.Identity, stop, done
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

const testInterval = 20 * time.Millisecond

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

func seedDatabase(t *testing.T, database string) {
	t.Helper()
	if dsn.IsPostgres(database) {
		return
	}
	if _, err := os.Stat(database); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the system's database %s exists already: %v", database, err)
	}
	planetest.InstallSQLite(t, database)
}

func apiAddresses(processes []*process) []string {
	var addresses []string
	for _, p := range processes[1:] {
		addresses = append(addresses, p.address)
	}
	return addresses
}
