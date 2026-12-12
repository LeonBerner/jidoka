package controlplane

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/fakegh"
)

func handlerListeningOn(t *testing.T, listen string) http.Handler {
	t.Helper()
	loaded := testConfig()
	loaded.Server.Listen = listen
	return handlerFor(t, loaded)
}

func handlerFor(t *testing.T, loaded config.Config) http.Handler {
	t.Helper()
	fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)
	server, err := New(loaded, stores, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	return server.Handler()
}

func serveWithHost(handler http.Handler, path, host string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Host = host
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestLoopbackListenAcceptsLoopbackHosts(t *testing.T) {
	for _, listen := range []string{"127.0.0.1:7331", "[::1]:7331", "localhost:7331"} {
		handler := handlerListeningOn(t, listen)
		for _, host := range []string{"localhost", "localhost:7331", "127.0.0.1", "127.0.0.1:7331", "[::1]", "[::1]:7331"} {
			for _, path := range []string{"/healthz", "/"} {
				if response := serveWithHost(handler, path, host); response.Code != http.StatusOK {
					t.Errorf("listen %s, Host %q, %s = %d: %s", listen, host, path, response.Code, response.Body)
				}
			}
		}
	}
}

func TestLoopbackListenRejectsOtherHosts(t *testing.T) {
	handler := handlerListeningOn(t, "127.0.0.1:7331")
	hosts := []string{
		"evil.example",
		"evil.example:7331",
		"",
		"localhost:",
		"localhost:port",
		"localhost:+80",
		"localhost:70000",
		"[::1",
		"::1",
		"localhost.evil.example",
		"127.0.0.2",
	}
	for _, host := range hosts {
		for _, path := range []string{"/healthz", "/api/jidoka.v1.JobService/ListJobs", "/"} {
			response := serveWithHost(handler, path, host)
			if response.Code != http.StatusMisdirectedRequest {
				t.Errorf("Host %q, %s = %d, want 421", host, path, response.Code)
				continue
			}
			if !strings.Contains(response.Body.String(), "misdirected request") {
				t.Errorf("Host %q, %s body = %q", host, path, response.Body)
			}
		}
	}
}

func TestNonLoopbackListenWithoutPublicURLNeedsTheTokenOnlyOptIn(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)
	for _, listen := range []string{"10.0.0.5:7331", "0.0.0.0:7331", ":7331"} {
		loaded := testConfig()
		loaded.Server.Listen = listen
		_, err := New(loaded, stores, testFactory(), "v1.2.3", io.Discard)
		if err == nil || !strings.Contains(err.Error(), "allow_token_only_public") {
			t.Errorf("listen %s without public_url started: %v", listen, err)
		}
	}
}

func TestNonLoopbackListenWithTheOptInServesAnyHost(t *testing.T) {
	for _, listen := range []string{"10.0.0.5:7331", "0.0.0.0:7331", ":7331"} {
		loaded := testConfig()
		loaded.Server.Listen = listen
		loaded.Auth.AllowTokenOnlyPublic = true
		handler := handlerFor(t, loaded)
		for _, host := range []string{"evil.example", "10.0.0.5:7331", "jidoka.internal"} {
			if response := serveWithHost(handler, "/healthz", host); response.Code != http.StatusOK {
				t.Errorf("listen %s, Host %q = %d: %s", listen, host, response.Code, response.Body)
			}
		}
	}
}

func TestIsLoopbackListen(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:7331":  true,
		"127.0.0.5:7331":  true,
		"[::1]:7331":      true,
		"localhost:7331":  true,
		"LOCALHOST:7331":  true,
		"10.0.0.5:7331":   false,
		"0.0.0.0:7331":    false,
		"[::]:7331":       false,
		":7331":           false,
		"example.com:443": false,
	}
	for listen, want := range cases {
		if got := isLoopbackListen(listen); got != want {
			t.Errorf("isLoopbackListen(%q) = %v, want %v", listen, got, want)
		}
	}
}

// resolverFunc answers each lookup with a function, so a test decides what a
// name resolves to and no test asks a real DNS server.
type resolverFunc func(ctx context.Context, host string) ([]netip.Addr, error)

func (lookup resolverFunc) LookupNetIP(ctx context.Context, _, host string) ([]netip.Addr, error) {
	return lookup(ctx, host)
}

// resolvesTo knows one name, the host of tokenOnlyConfig's public_url.
func resolvesTo(addresses ...string) resolverFunc {
	return func(_ context.Context, host string) ([]netip.Addr, error) {
		if host != "jidoka.example.net" {
			return nil, fmt.Errorf("lookup %s: no such host", host)
		}
		var answer []netip.Addr
		for _, address := range addresses {
			answer = append(answer, netip.MustParseAddr(address))
		}
		return answer, nil
	}
}

func tokenOnlyConfig() config.Config {
	loaded := testConfig()
	loaded.Server.PublicURL = "https://jidoka.example.net:8443"
	loaded.Auth.AllowTokenOnlyPublic = true
	return loaded
}

func TestTokenSignInWarnsWhenPublicURLResolvesToAPublicAddress(t *testing.T) {
	cases := []struct {
		name      string
		addresses []string
		public    string
	}{
		{"public IPv4", []string{"203.0.113.7"}, "203.0.113.7"},
		{"public IPv6", []string{"2001:db8::7"}, "2001:db8::7"},
		{"private and public", []string{"100.101.102.103", "fd7a:115c:a1e0::1", "203.0.113.7"}, "203.0.113.7"},
		{"next to RFC 1918", []string{"172.32.0.1"}, "172.32.0.1"},
		{"next to the shared space", []string{"100.128.0.1"}, "100.128.0.1"},
		{"RFC 1918", []string{"10.1.2.3", "172.20.0.1", "192.168.1.5"}, ""},
		{"shared space", []string{"100.64.0.1", "100.127.255.254"}, ""},
		{"IPv4 written as IPv6", []string{"::ffff:100.101.102.103"}, ""},
		{"unique local", []string{"fd7a:115c:a1e0::1"}, ""},
		{"link-local", []string{"169.254.10.1", "fe80::1"}, ""},
		{"loopback", []string{"127.0.0.1", "::1"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			warning := PublicTokenSignInWarning(t.Context(), tokenOnlyConfig(), resolvesTo(c.addresses...))
			if c.public == "" {
				if warning != "" {
					t.Fatalf("%v warned: %s", c.addresses, warning)
				}
				return
			}
			for _, want := range []string{"jidoka.example.net", c.public, "GitHub sign-in"} {
				if !strings.Contains(warning, want) {
					t.Errorf("warning for %v = %q, want it to name %q", c.addresses, warning, want)
				}
			}
		})
	}
}

func TestTokenSignInWarningStaysQuietWhenTheLookupFails(t *testing.T) {
	failed := resolverFunc(func(context.Context, string) ([]netip.Addr, error) {
		return nil, errors.New("lookup jidoka.example.net: no such host")
	})
	if warning := PublicTokenSignInWarning(t.Context(), tokenOnlyConfig(), failed); warning != "" {
		t.Fatalf("a failed lookup warned: %s", warning)
	}
}

func TestTokenSignInWarningWaitsAtMostTwoSecondsForTheLookup(t *testing.T) {
	slow := resolverFunc(func(ctx context.Context, _ string) ([]netip.Addr, error) {
		deadline, bounded := ctx.Deadline()
		if !bounded {
			t.Error("the lookup has no deadline")
		} else if wait := time.Until(deadline); wait > 2*time.Second {
			t.Errorf("the lookup may take %v", wait)
		}
		return nil, context.DeadlineExceeded
	})
	if warning := PublicTokenSignInWarning(t.Context(), tokenOnlyConfig(), slow); warning != "" {
		t.Fatalf("a lookup that timed out warned: %s", warning)
	}
}

func TestTokenSignInWarningLooksOnlyAtTokenOnlySignInBeyondLoopback(t *testing.T) {
	public := resolverFunc(func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("203.0.113.7")}, nil
	})
	github := tokenOnlyConfig()
	github.Auth.GitHub.Enabled = true
	loopback := tokenOnlyConfig()
	loopback.Server.PublicURL = "http://127.0.0.1:7331"
	unset := tokenOnlyConfig()
	unset.Server.PublicURL = ""
	for name, loaded := range map[string]config.Config{"GitHub sign-in": github, "loopback public_url": loopback, "no public_url": unset} {
		if warning := PublicTokenSignInWarning(t.Context(), loaded, public); warning != "" {
			t.Errorf("%s warned: %s", name, warning)
		}
	}
}
