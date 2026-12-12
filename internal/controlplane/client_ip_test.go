package controlplane

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// A request is counted by the address the first trusted proxy saw. Only a
// trusted sender's X-Forwarded-For counts, and only the entries the proxies
// added to it, never one the person could have written.
func TestARequestCountsAsTheAddressATrustedProxySaw(t *testing.T) {
	proxies := config.Proxies{netip.MustParsePrefix("10.0.0.0/24"), netip.MustParsePrefix("fd00::/8")}
	for _, tc := range []struct {
		name    string
		proxies config.Proxies
		remote  string
		header  []string
		hops    int
		client  string
	}{
		{"an untrusted sender counts as itself whatever the header says", proxies, "203.0.113.7:5000", []string{"198.51.100.1"}, 1, "203.0.113.7"},
		{"no proxies trust no sender", nil, "10.0.0.2:5000", []string{"198.51.100.1"}, 1, "10.0.0.2"},
		{"a trusted proxy names the person", proxies, "10.0.0.2:5000", []string{"198.51.100.1"}, 1, "198.51.100.1"},
		{"a forged leftmost entry is passed over", proxies, "10.0.0.2:5000", []string{"192.0.2.66, 198.51.100.1"}, 1, "198.51.100.1"},
		{"a bracketed IPv6 entry", proxies, "10.0.0.2:5000", []string{"[2001:db8::1]"}, 1, "2001:db8::1"},
		{"an IPv6 entry with a port", proxies, "10.0.0.2:5000", []string{"[2001:db8::1]:443"}, 1, "2001:db8::1"},
		{"an IPv4 entry with a port", proxies, "10.0.0.2:5000", []string{"198.51.100.1:5678"}, 1, "198.51.100.1"},
		{"a trusted IPv6 proxy", proxies, "[fd00::2]:443", []string{"198.51.100.1"}, 1, "198.51.100.1"},
		{"a chain of two trusted proxies", proxies, "10.0.0.2:5000", []string{"192.0.2.66, 198.51.100.1, 10.0.0.1"}, 2, "198.51.100.1"},
		{"header lines join in order", proxies, "10.0.0.2:5000", []string{"192.0.2.66, 198.51.100.1", "10.0.0.1"}, 2, "198.51.100.1"},
		{"an empty first line hides nothing", proxies, "10.0.0.2:5000", []string{"", "198.51.100.1"}, 1, "198.51.100.1"},
		{"an entry that is not an address leaves the proxy", proxies, "10.0.0.2:5000", []string{"198.51.100.1, unknown"}, 1, "10.0.0.2"},
		{"an entry that is not an address stops at the last proxy", proxies, "10.0.0.2:5000", []string{"198.51.100.1, _hidden, 10.0.0.1"}, 3, "10.0.0.1"},
		{"a header shorter than the chain counts only the sender's entry", proxies, "10.0.0.2:5000", []string{"192.0.2.66, 198.51.100.1"}, 3, "198.51.100.1"},
		{"a proxy that adds no header counts as itself", proxies, "10.0.0.2:5000", nil, 1, "10.0.0.2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tc.remote
			for _, line := range tc.header {
				r.Header.Add("X-Forwarded-For", line)
			}
			client, peer := requestFrom(r, tc.proxies, tc.hops)
			if client.String() != tc.client {
				t.Errorf("client = %s, want %s", client, tc.client)
			}
			if want := netip.MustParseAddrPort(tc.remote).Addr(); peer != want {
				t.Errorf("peer = %s, want %s", peer, want)
			}
		})
	}
}

// signInFrom tries to sign in with a wrong token, as a request from remote that
// carries X-Forwarded-For lines.
func signInFrom(handler http.Handler, remote string, forwardedFor ...string) int {
	r := httptest.NewRequest(http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", strings.NewReader(`{"token":"wrong"}`))
	r.Host = "127.0.0.1"
	r.RemoteAddr = remote
	r.Header.Set("Content-Type", "application/json")
	for _, line := range forwardedFor {
		r.Header.Add("X-Forwarded-For", line)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w.Code
}

// newServerBehind is a control plane that trusts the proxy at 10.0.0.2 and
// writes its log to log.
func newServerBehind(t *testing.T, log io.Writer) *Server {
	t.Helper()
	fakegh.Install(t, testConfig().GitHub.Handle)
	cfg := testConfig()
	cfg.Server.TrustedProxies = config.Proxies{netip.MustParsePrefix("10.0.0.2/32")}
	cfg.Server.TrustedProxyHops = 1
	server, err := New(cfg, openTestStores(t), testFactory(), "v1.2.3", log)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

// Whatever X-Forwarded-For says, attempts to sign in are counted against the
// person's address, so a new header each time buys no more of them.
func TestTheSignInLimitHoldsWhateverXForwardedForSays(t *testing.T) {
	handler := newServerBehind(t, io.Discard).Handler()
	for _, tc := range []struct {
		name string
		send func(attempt int) int
	}{
		{"from a sender that is not a proxy", func(attempt int) int {
			return signInFrom(handler, "192.0.2.1:4321", fmt.Sprintf("198.51.100.%d", attempt))
		}},
		{"through the proxy, with a forged first line", func(attempt int) int {
			return signInFrom(handler, "10.0.0.2:4321", fmt.Sprintf("198.51.100.%d", attempt), "203.0.113.5")
		}},
		{"from one IPv6 /64", func(attempt int) int {
			return signInFrom(handler, "10.0.0.2:4321", fmt.Sprintf("[2001:db8:1:2::%x]", attempt))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for attempt := range identity.DefaultSignInAttempts {
				if code := tc.send(attempt + 1); code != http.StatusUnauthorized {
					t.Fatalf("attempt %d = %d, want 401", attempt+1, code)
				}
			}
			if code := tc.send(250); code != http.StatusTooManyRequests {
				t.Fatalf("an attempt over the limit = %d, want 429", code)
			}
		})
	}
}

// The audit log keeps the address that connected, peer, beside the person's,
// ip, so a forged address can be told from a real one. A header from a sender
// that is not a proxy is ignored, and said so once.
func TestTheAuditLogRecordsWhoSentARequest(t *testing.T) {
	var log, audit bytes.Buffer
	server := newServerBehind(t, &log)
	server.auditLog = newAuditLogger(&audit)
	handler := server.Handler()

	signInFrom(handler, "10.0.0.2:4321", "198.51.100.1")
	signInFrom(handler, "192.0.2.1:4321", "198.51.100.1")
	signInFrom(handler, "192.0.2.9:4321", "198.51.100.1")

	type record struct {
		Action, IP, Peer string
	}
	var got []record
	for _, line := range strings.Split(strings.TrimSpace(audit.String()), "\n") {
		var entry record
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("audit line %q: %v", line, err)
		}
		got = append(got, entry)
	}
	want := []record{
		{"auth.login.denied", "198.51.100.1", "10.0.0.2"},
		{"auth.login.denied", "192.0.2.1", "192.0.2.1"},
		{"auth.login.denied", "192.0.2.9", "192.0.2.9"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("audit = %v, want %v", got, want)
	}
	if warnings := strings.Count(log.String(), "ignored X-Forwarded-For"); warnings != 1 || !strings.Contains(log.String(), "from 192.0.2.1,") {
		t.Fatalf("log = %q, want one warning that names 192.0.2.1", log.String())
	}
}
