package controlplane

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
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

// proxiesOf is server.trusted_proxies for the given CIDRs.
func proxiesOf(cidrs ...string) config.Proxies {
	proxies := make(config.Proxies, 0, len(cidrs))
	for _, cidr := range cidrs {
		proxies = append(proxies, netip.MustParsePrefix(cidr))
	}
	return proxies
}

// A request counts as the address the first trusted proxy saw. Only a trusted
// sender's X-Forwarded-For is read, from the right, and only past entries a
// trusted proxy wrote. The first entry no trusted proxy wrote is the client,
// and nothing further left is read.
func TestARequestCountsAsTheAddressATrustedProxySaw(t *testing.T) {
	proxies := proxiesOf("10.0.0.0/24", "fd00::/8")
	// Cloud Run's front end at 10.0.0.2, alone and behind an external
	// Application Load Balancer whose forwarding rule is 34.120.0.10.
	frontEnd := proxiesOf("10.0.0.2/32")
	behindLoadBalancer := proxiesOf("10.0.0.2/32", "34.120.0.10/32")
	for _, tc := range []struct {
		name    string
		proxies config.Proxies
		remote  string
		header  []string
		client  string
	}{
		{"an untrusted sender counts as itself whatever the header says", proxies, "203.0.113.7:5000", []string{"198.51.100.1"}, "203.0.113.7"},
		{"no proxies trust no sender", nil, "10.0.0.2:5000", []string{"198.51.100.1"}, "10.0.0.2"},
		{"a trusted proxy names the person", proxies, "10.0.0.2:5000", []string{"198.51.100.1"}, "198.51.100.1"},
		{"a forged leftmost entry is passed over", proxies, "10.0.0.2:5000", []string{"192.0.2.66, 198.51.100.1"}, "198.51.100.1"},
		{"a bracketed IPv6 entry", proxies, "10.0.0.2:5000", []string{"[2001:db8::1]"}, "2001:db8::1"},
		{"an IPv6 entry with a port", proxies, "10.0.0.2:5000", []string{"[2001:db8::1]:443"}, "2001:db8::1"},
		{"an IPv4 entry with a port", proxies, "10.0.0.2:5000", []string{"198.51.100.1:5678"}, "198.51.100.1"},
		{"an IPv4 entry written as IPv6", proxies, "10.0.0.2:5000", []string{"::ffff:198.51.100.1"}, "198.51.100.1"},
		{"a trusted IPv6 proxy", proxies, "[fd00::2]:443", []string{"198.51.100.1"}, "198.51.100.1"},
		{"a chain of trusted proxies is passed over", proxies, "10.0.0.2:5000", []string{"192.0.2.66, 198.51.100.1, 10.0.0.1, fd00::9"}, "198.51.100.1"},
		{"header lines join in order", proxies, "10.0.0.2:5000", []string{"192.0.2.66, 198.51.100.1", "10.0.0.1"}, "198.51.100.1"},
		{"an empty first line hides nothing", proxies, "10.0.0.2:5000", []string{"", "198.51.100.1"}, "198.51.100.1"},
		{"a request that skips the outer proxy counts as the address the inner one saw", frontEnd, "10.0.0.2:5000", []string{"6.6.6.6, 203.0.113.9"}, "203.0.113.9"},
		{"behind a trusted load balancer, the address it saw", behindLoadBalancer, "10.0.0.2:5000", []string{"198.51.100.1, 34.120.0.10"}, "198.51.100.1"},
		{"a request around the load balancer that writes its entry counts as its sender", behindLoadBalancer, "10.0.0.2:5000", []string{"6.6.6.6, 34.120.0.10, 203.0.113.9"}, "203.0.113.9"},
		{"every entry trusted counts as the leftmost", proxies, "10.0.0.2:5000", []string{"10.0.0.7, 10.0.0.1"}, "10.0.0.7"},
		{"an entry that is not an address leaves the proxy", proxies, "10.0.0.2:5000", []string{"198.51.100.1, unknown"}, "10.0.0.2"},
		{"an entry that is not an address stops at the last trusted hop", proxies, "10.0.0.2:5000", []string{"198.51.100.1, _hidden, 10.0.0.1"}, "10.0.0.1"},
		{"an empty entry stops at the last trusted hop", proxies, "10.0.0.2:5000", []string{"198.51.100.1,, 10.0.0.1"}, "10.0.0.1"},
		{"a proxy that adds no header counts as itself", proxies, "10.0.0.2:5000", nil, "10.0.0.2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tc.remote
			for _, line := range tc.header {
				r.Header.Add("X-Forwarded-For", line)
			}
			client, peer := requestFrom(r, tc.proxies)
			if client.String() != tc.client {
				t.Errorf("client = %s, want %s", client, tc.client)
			}
			if want := netip.MustParseAddrPort(tc.remote).Addr(); peer != want {
				t.Errorf("peer = %s, want %s", peer, want)
			}
		})
	}
}

// A trusted sender's X-Forwarded-For is read in place, so a header of 1 MiB
// costs no allocation, even when every entry in it is passed over.
func TestReadingXForwardedForAllocatesNothing(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.0.0.2:5000"
	r.Header.Set("X-Forwarded-For", "10.0.0.7"+strings.Repeat(", 10.0.0.1", 1<<20/len(", 10.0.0.1")))
	proxies := proxiesOf("10.0.0.0/24")
	var client netip.Addr
	if allocs := testing.AllocsPerRun(10, func() { client, _ = requestFrom(r, proxies) }); allocs != 0 {
		t.Errorf("reading a 1 MiB X-Forwarded-For allocates %.0f times, want none", allocs)
	}
	if client != netip.MustParseAddr("10.0.0.7") {
		t.Errorf("client = %s, want the leftmost entry, 10.0.0.7", client)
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

// newServerBehind is a control plane that trusts the proxies at cidrs and
// writes its log to log.
func newServerBehind(t *testing.T, log io.Writer, cidrs ...string) *Server {
	t.Helper()
	fakegh.Install(t, testConfig().GitHub.Handle)
	cfg := testConfig()
	cfg.Server.TrustedProxies = proxiesOf(cidrs...)
	server, err := New(cfg, openTestStores(t), testFactory(), "v1.2.3", log)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

// Whatever X-Forwarded-For says, attempts to sign in are counted against the
// person's address, so a new header each time buys no more of them.
func TestTheSignInLimitHoldsWhateverXForwardedForSays(t *testing.T) {
	handler := newServerBehind(t, io.Discard, "10.0.0.2/32").Handler()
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

// Attempts that skip the load balancer and name another address in
// X-Forwarded-For count against their sender, so they cannot lock that
// address out of signing in.
func TestAttemptsAroundTheLoadBalancerCannotLockAnotherAddressOut(t *testing.T) {
	handler := newServerBehind(t, io.Discard, "10.0.0.2/32", "34.120.0.10/32").Handler()
	for range identity.DefaultSignInAttempts + 1 {
		signInFrom(handler, "10.0.0.2:4321", "6.6.6.6, 203.0.113.9")
	}
	if code := signInFrom(handler, "10.0.0.2:4321", "6.6.6.6, 34.120.0.10"); code != http.StatusUnauthorized {
		t.Fatalf("6.6.6.6 signing in through the load balancer = %d, want 401", code)
	}
	if code := signInFrom(handler, "10.0.0.2:4321", "203.0.113.9"); code != http.StatusTooManyRequests {
		t.Fatalf("the sender of the attempts = %d, want 429", code)
	}
}

// The audit log keeps the address that connected, peer, beside the person's,
// ip, so a forged address can be told from a real one.
func TestTheAuditLogRecordsWhoSentARequest(t *testing.T) {
	var audit bytes.Buffer
	server := newServerBehind(t, io.Discard, "10.0.0.2/32")
	server.auditLog = newAuditLogger(&audit)
	handler := server.Handler()

	signInFrom(handler, "10.0.0.2:4321", "198.51.100.1")
	signInFrom(handler, "192.0.2.1:4321", "198.51.100.1")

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
	}
	if !slices.Equal(got, want) {
		t.Fatalf("audit = %v, want %v", got, want)
	}
}

// X-Forwarded-For from a sender that is not a proxy is ignored, and the log
// says so once for each sender, so another sender cannot use up the line that
// would name a proxy missing from the list. It names the first eight.
func TestTheLogNamesEachSenderWhoseHeaderItIgnored(t *testing.T) {
	var log bytes.Buffer
	handler := newServerBehind(t, &log, "10.0.0.2/32").Handler()
	for range 3 {
		signInFrom(handler, "192.0.2.1:4321", "198.51.100.1")
	}
	signInFrom(handler, "10.0.0.2:4321", "198.51.100.1")
	signInFrom(handler, "172.17.0.1:4321", "198.51.100.1")
	for sender := range 20 {
		signInFrom(handler, fmt.Sprintf("192.0.2.%d:4321", 100+sender), "198.51.100.1")
	}

	var named []string
	for _, line := range strings.Split(strings.TrimSpace(log.String()), "\n") {
		if sender, ok := strings.CutPrefix(line, "jidoka: ignored X-Forwarded-For from "); ok {
			named = append(named, strings.SplitN(sender, ",", 2)[0])
		}
	}
	want := []string{"192.0.2.1", "172.17.0.1", "192.0.2.100", "192.0.2.101", "192.0.2.102", "192.0.2.103", "192.0.2.104", "192.0.2.105"}
	if !slices.Equal(named, want) {
		t.Fatalf("the log names %v, want %v", named, want)
	}
}

// interfaceAddrs is what net.InterfaceAddrs gives for the given CIDRs: each
// interface's address with its network's mask, and IPv4 in 16 bytes.
func interfaceAddrs(cidrs ...string) []net.Addr {
	addrs := make([]net.Addr, 0, len(cidrs))
	for _, cidr := range cidrs {
		ip, network, err := net.ParseCIDR(cidr)
		if err != nil {
			panic(err)
		}
		addrs = append(addrs, &net.IPNet{IP: ip, Mask: network.Mask})
	}
	return addrs
}

// Every process on a machine, agent steps included, can connect from the
// machine's own addresses and from loopback. Trusting one lets them name any
// address, as a step in the Docker image did when Docker gave Jidoka the
// address the docs trusted for the proxy.
func TestStartWarnsAboutATrustedAddressThisMachineCanConnectFrom(t *testing.T) {
	// Jidoka's container on the docs' network, and a Cloud Run container,
	// whose sandbox may give it a link-local address.
	container := interfaceAddrs("127.0.0.1/8", "::1/128", "172.30.0.2/24", "fe80::42:acff:fe1e:2/64")
	cloudRun := interfaceAddrs("127.0.0.1/8", "::1/128", "169.254.8.1/30")
	for _, tc := range []struct {
		name    string
		trusted string
		own     []net.Addr
		named   string
	}{
		{"the container's own address", "172.30.0.2/32", container, "server.trusted_proxies trusts 172.30.0.2, an address of this machine"},
		{"a range that holds it", "172.30.0.0/24", container, "server.trusted_proxies trusts 172.30.0.0/24, which holds 172.30.0.2, an address of this machine"},
		{"loopback", "127.0.0.1/32", container, "trusts 127.0.0.1, an address"},
		{"the loopback range", "127.0.0.0/8", container, "trusts 127.0.0.0/8, which holds 127.0.0.1, an address"},
		{"IPv6 loopback", "::1/128", container, "trusts ::1, an address"},
		{"a loopback address no interface lists", "127.0.0.2/32", container, "trusts 127.0.0.2, an address"},
		{"loopback when the interfaces are unknown", "127.0.0.1/32", nil, "trusts 127.0.0.1, an address"},
		{"an IPv6 link-local range", "fe80::/10", container, "trusts fe80::/10, which holds fe80::42:acff:fe1e:2, an address"},
		{"Cloud Run's link-local guess", "169.254.0.0/16", cloudRun, "trusts 169.254.0.0/16, which holds 169.254.8.1, an address"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			warnings := TrustedProxyWarnings(proxiesOf(tc.trusted), tc.own, nil)
			if len(warnings) != 1 {
				t.Fatalf("warnings = %q, want one", warnings)
			}
			for _, want := range []string{tc.named, "agent steps included, can connect from it and name any address", "only if no code you do not trust runs here"} {
				if !strings.Contains(warnings[0], want) {
					t.Errorf("warning = %q, want it to say %q", warnings[0], want)
				}
			}
		})
	}
}

// Anything that connects from an address in a trusted range can name any
// address, so a range wider than one address is said out loud, except
// link-local, which only the machine and its link use.
func TestStartWarnsThatEveryAddressInATrustedRangeIsBelieved(t *testing.T) {
	loopbackOnly := interfaceAddrs("127.0.0.1/8", "::1/128")
	for _, trusted := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.1.0/24", "100.64.0.0/10", "fc00::/7", "34.120.0.0/16", "172.30.0.2/31"} {
		warnings := TrustedProxyWarnings(proxiesOf(trusted), loopbackOnly, nil)
		want := "server.trusted_proxies believes X-Forwarded-For from every address in " + trusted + ", so only proxies may use those addresses"
		if !slices.Equal(warnings, []string{want}) {
			t.Errorf("%s: warnings = %q, want %q", trusted, warnings, want)
		}
	}
}

func TestStartSaysNothingAboutAProxysOwnAddressOrLinkLocal(t *testing.T) {
	container := interfaceAddrs("127.0.0.1/8", "::1/128", "172.30.0.129/24")
	proxies := proxiesOf("172.30.0.2/32", "34.120.0.10/32", "2001:db8::2/128", "169.254.0.0/16", "169.254.8.0/24", "fe80::/10")
	if warnings := TrustedProxyWarnings(proxies, container, nil); len(warnings) != 0 {
		t.Fatalf("warnings = %q, want none", warnings)
	}
}

// Behind a port Docker publishes, every process on the host connects from the
// container's gateway, and so does a step that reaches the host. Trusting the
// gateway warns; trusting a proxy on a network of its own does not.
func TestTrustingTheGatewayWarns(t *testing.T) {
	// /proc/net/route in a container on Docker's default bridge network.
	routes := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"eth0\t00000000\t010011AC\t0003\t0\t0\t0\t00000000\t0\t0\t0\n" +
		"eth0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n"
	gateways := DefaultGateways(routes)
	if want := []netip.Addr{netip.MustParseAddr("172.17.0.1")}; !slices.Equal(gateways, want) {
		t.Fatalf("DefaultGateways = %v, want %v", gateways, want)
	}
	if got := DefaultGateways("not a route table"); len(got) != 0 {
		t.Fatalf("DefaultGateways of junk = %v, want none", got)
	}

	warnings := TrustedProxyWarnings(proxiesOf("172.17.0.1/32"), nil, gateways)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "172.17.0.1, this machine's gateway") {
		t.Fatalf("trusting the gateway warned %q, want one warning naming it", warnings)
	}
	// docs/remote-access.md's network: the proxy at .2, Docker's gateway at .128.
	quiet := TrustedProxyWarnings(proxiesOf("172.30.0.2/32"), nil, []netip.Addr{netip.MustParseAddr("172.30.0.128")})
	if len(quiet) != 0 {
		t.Fatalf("trusting a proxy on a network of its own warned %q", quiet)
	}
}
