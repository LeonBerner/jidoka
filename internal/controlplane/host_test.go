package controlplane_test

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

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/controlplane"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
)

func newServer(t *testing.T, change func(*config.Config), log io.Writer) (*controlplane.Server, controlplane.Stores) {
	t.Helper()
	settings, stores := planetest.Config(), planetest.OpenStores(t)
	change(&settings)
	server, err := controlplane.New(settings, stores, planetest.Steps(), planetest.Version, log)
	if err != nil {
		t.Fatal(err)
	}
	return server, stores
}

func handlerOf(t *testing.T, change func(*config.Config)) http.Handler {
	t.Helper()
	server, _ := newServer(t, change, io.Discard)
	return server.Handler(controlplane.RoleAll)
}

func listeningOn(listen string) func(*config.Config) {
	return func(settings *config.Config) { settings.Server.Listen = listen }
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
		handler := handlerOf(t, listeningOn(listen))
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
	handler := handlerOf(t, listeningOn("127.0.0.1:7331"))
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
		for _, path := range []string{"/healthz", "/api/tsune.v1.JobService/ListJobs", "/"} {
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
	stores := planetest.OpenStores(t)
	for _, listen := range []string{"10.0.0.5:7331", "0.0.0.0:7331", ":7331"} {
		settings := planetest.Config()
		settings.Server.Listen = listen
		_, err := controlplane.New(settings, stores, planetest.Steps(), planetest.Version, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "allow_token_only_public") {
			t.Errorf("listen %s without public_url started: %v", listen, err)
		}
	}
}

func TestNonLoopbackListenWithTheOptInServesAnyHost(t *testing.T) {
	for _, listen := range []string{"10.0.0.5:7331", "0.0.0.0:7331", ":7331"} {
		handler := handlerOf(t, func(settings *config.Config) {
			settings.Server.Listen, settings.Auth.AllowTokenOnlyPublic = listen, true
		})
		for _, host := range []string{"evil.example", "10.0.0.5:7331", "tsune.internal"} {
			if response := serveWithHost(handler, "/healthz", host); response.Code != http.StatusOK {
				t.Errorf("listen %s, Host %q = %d: %s", listen, host, response.Code, response.Body)
			}
		}
	}
}

type resolverFunc func(ctx context.Context, host string) ([]netip.Addr, error)

func (lookup resolverFunc) LookupNetIP(ctx context.Context, _, host string) ([]netip.Addr, error) {
	return lookup(ctx, host)
}

func resolvesTo(addresses ...string) resolverFunc {
	return func(_ context.Context, host string) ([]netip.Addr, error) {
		if host != "tsune.example.net" {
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
	loaded := planetest.Config()
	loaded.Server.PublicURL = "https://tsune.example.net:8443"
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
			warning := controlplane.PublicTokenSignInWarning(t.Context(), tokenOnlyConfig(), resolvesTo(c.addresses...))
			if c.public == "" {
				if warning != "" {
					t.Fatalf("%v warned: %s", c.addresses, warning)
				}
				return
			}
			for _, want := range []string{"tsune.example.net", c.public, "GitHub sign-in"} {
				if !strings.Contains(warning, want) {
					t.Errorf("warning for %v = %q, want it to name %q", c.addresses, warning, want)
				}
			}
		})
	}
}

func TestTokenSignInWarningStaysQuietWhenTheLookupFails(t *testing.T) {
	failed := resolverFunc(func(context.Context, string) ([]netip.Addr, error) {
		return nil, errors.New("lookup tsune.example.net: no such host")
	})
	if warning := controlplane.PublicTokenSignInWarning(t.Context(), tokenOnlyConfig(), failed); warning != "" {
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
	if warning := controlplane.PublicTokenSignInWarning(t.Context(), tokenOnlyConfig(), slow); warning != "" {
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
		if warning := controlplane.PublicTokenSignInWarning(t.Context(), loaded, public); warning != "" {
			t.Errorf("%s warned: %s", name, warning)
		}
	}
}

func TestARefusedRequestTellsAConnectClientWhy(t *testing.T) {
	const loopback, everywhere = "127.0.0.1:8080", "0.0.0.0:8080"
	for name, test := range map[string]struct {
		listen, publicURL, host, origin, message string
		code                                     connect.Code
	}{
		"another host":                              {listen: everywhere, publicURL: publicURL, host: "tsune.alias.example", message: "server.public_url", code: connect.CodeUnknown},
		"another host on loopback":                  {listen: loopback, publicURL: publicURL, host: "tsune.alias.example", message: "server.public_url", code: connect.CodeUnknown},
		"another host on loopback, with no address": {listen: loopback, host: "tsune.alias.example", message: "server.public_url", code: connect.CodeUnknown},
		"another origin":                            {listen: everywhere, publicURL: publicURL, host: "tsune.example.com", origin: "https://other.example", message: "cross-origin", code: connect.CodePermissionDenied},
	} {
		handler := handlerOf(t, func(settings *config.Config) {
			settings.Server.Listen, settings.Server.PublicURL, settings.Auth.AllowTokenOnlyPublic = test.listen, test.publicURL, true
		})
		transport := roundTrip(func(request *http.Request) *http.Response {
			request.Host = test.host
			if test.origin != "" {
				request.Header.Set("Origin", test.origin)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			return recorder.Result()
		})
		client := tsunev1connect.NewServerServiceClient(&http.Client{Transport: transport}, publicURL+"/api")
		_, err := client.GetServer(t.Context(), connect.NewRequest(&tsunev1.GetServerRequest{}))
		if connect.CodeOf(err) != test.code || !strings.Contains(err.Error(), test.message) {
			t.Errorf("%s: %v, want %s that says %q", name, err, test.code, test.message)
		}
	}
}

type roundTrip func(*http.Request) *http.Response

func (answer roundTrip) RoundTrip(request *http.Request) (*http.Response, error) {
	return answer(request), nil
}
