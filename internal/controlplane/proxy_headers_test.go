package controlplane

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/database/databasetest"
	"github.com/LeonBerner/tsune/internal/factory"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
)

func TestTheProxysHeadersNeverReachAHandler(t *testing.T) {
	secret := strings.Repeat("p", config.MinProxySecretLength)
	var settings config.Config
	settings.GitHub.Handle, settings.Server.DefaultPipeline, settings.Server.Listen = "tsune-bot", "default", "127.0.0.1:0"
	settings.Server.TrustedProxies = config.Proxies{netip.MustParsePrefix("10.0.0.2/32")}
	settings.Auth.Proxy = config.ProxySignIn{Header: "X-Forwarded-Email", Match: config.MatchEmail, Secret: secret}
	loaded := &factory.Factory{Pipelines: map[string]factory.Pipeline{"default": {Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "true"}}}}}
	db := databasetest.OpenSQLite(t)
	server, err := New(settings, Stores{Workflows: databasetest.SQLitePath(t), Jobs: jobstore.New(db), Factory: factory.NewStore(db, nil), Database: db}, loaded, "v", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, remote string
		secrets      []string
		claimed      bool
	}{
		{"an untrusted sender", "192.0.2.1:4000", []string{secret}, false},
		{"the proxy's address without the secret", "10.0.0.2:4000", nil, false},
		{"the proxy with its secret", "10.0.0.2:4000", []string{secret}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen http.Header
			var claim proxyClaim
			var claimed bool
			handler := server.proxyHeaders(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				seen = r.Header
				claim, claimed = proxyClaimIn(r)
			}))
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tc.remote
			r.Header.Set("X-Forwarded-Email", "alice@example.com")
			for _, each := range tc.secrets {
				r.Header.Add(config.ProxySecretHeader, each)
			}
			handler.ServeHTTP(httptest.NewRecorder(), r)
			if seen.Get("X-Forwarded-Email") != "" || seen.Get(config.ProxySecretHeader) != "" {
				t.Fatalf("the handler saw %v", seen)
			}
			if claimed != tc.claimed || (claimed && (len(claim) != 1 || claim[0] != "alice@example.com")) {
				t.Fatalf("claim = %v (%v), want one only from the proxy with its secret", claim, claimed)
			}
		})
	}
}
