package controlplane_test

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func proxiesOf(cidrs ...string) config.Proxies {
	proxies := make(config.Proxies, 0, len(cidrs))
	for _, cidr := range cidrs {
		proxies = append(proxies, netip.MustParsePrefix(cidr))
	}
	return proxies
}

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

func behind(cidrs ...string) func(*config.Config) {
	return func(settings *config.Config) { settings.Server.TrustedProxies = proxiesOf(cidrs...) }
}

func TestTheSignInLimitHoldsWhateverXForwardedForSays(t *testing.T) {
	handler := handlerOf(t, behind("10.0.0.2/32"))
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

func TestTheSignInLimitCountsAnIPv4AddressInIPv6AsThatAddress(t *testing.T) {
	handler := handlerOf(t, behind("10.0.0.2/32"))
	from := func(client string) int { return signInFrom(handler, "10.0.0.2:4321", client) }
	for range identity.DefaultSignInAttempts {
		from("198.51.100.7")
	}
	for _, client := range []string{"::ffff:198.51.100.7", "64:ff9b::198.51.100.7", "64:ff9b:1::198.51.100.7"} {
		if code := from(client); code != http.StatusTooManyRequests {
			t.Fatalf("%s, which carries 198.51.100.7, = %d, want 429", client, code)
		}
	}
	for _, client := range []string{"64:ff9b::198.51.100.8", "64:ff9b:1::198.51.100.9"} {
		if code := from(client); code != http.StatusUnauthorized {
			t.Fatalf("%s, which carries another IPv4 address, = %d, want 401", client, code)
		}
	}
}

func TestAttemptsAroundTheLoadBalancerCannotLockAnotherAddressOut(t *testing.T) {
	handler := handlerOf(t, behind("10.0.0.2/32", "34.120.0.10/32"))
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

func TestTheAuditLogRecordsWhoSentARequest(t *testing.T) {
	var log planetest.Log
	server, _ := newServer(t, behind("10.0.0.2/32"), &log)
	handler := server.Handler(controlplane.RoleAll)
	signInFrom(handler, "10.0.0.2:4321", "198.51.100.1")
	signInFrom(handler, "192.0.2.1:4321", "198.51.100.1")

	var got [][3]string
	for _, record := range log.AuditRecords() {
		got = append(got, [3]string{record.Action, record.IP, record.Peer})
	}
	want := [][3]string{
		{"auth.login.denied", "198.51.100.1", "10.0.0.2"},
		{"auth.login.denied", "192.0.2.1", "192.0.2.1"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("audit = %v, want %v", got, want)
	}
}

func TestTheLogNamesEachSenderWhoseHeaderItIgnored(t *testing.T) {
	var log planetest.Log
	server, _ := newServer(t, behind("10.0.0.2/32"), &log)
	handler := server.Handler(controlplane.RoleAll)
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

func TestStartWarnsAboutATrustedAddressThisMachineCanConnectFrom(t *testing.T) {
	// Jidoka's container on the docs' network.
	container := interfaceAddrs("127.0.0.1/8", "::1/128", "172.30.0.2/24", "fe80::42:acff:fe1e:2/64")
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			warnings := controlplane.TrustedProxyWarnings(proxiesOf(tc.trusted), tc.own, nil)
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

func TestStartWarnsThatEveryAddressInATrustedRangeIsBelieved(t *testing.T) {
	loopbackOnly := interfaceAddrs("127.0.0.1/8", "::1/128")
	for _, trusted := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.1.0/24", "100.64.0.0/10", "fc00::/7", "34.120.0.0/16", "172.30.0.2/31", "169.254.0.0/16", "fe80::/10"} {
		warnings := controlplane.TrustedProxyWarnings(proxiesOf(trusted), loopbackOnly, nil)
		want := "server.trusted_proxies believes X-Forwarded-For from every address in " + trusted + ", so only proxies may use those addresses"
		if !slices.Equal(warnings, []string{want}) {
			t.Errorf("%s: warnings = %q, want %q", trusted, warnings, want)
		}
	}
}

func TestStartSaysNothingAboutAProxysOwnAddress(t *testing.T) {
	container := interfaceAddrs("127.0.0.1/8", "::1/128", "172.30.0.129/24")
	proxies := proxiesOf("172.30.0.2/32", "34.120.0.10/32", "2001:db8::2/128")
	if warnings := controlplane.TrustedProxyWarnings(proxies, container, nil); len(warnings) != 0 {
		t.Fatalf("warnings = %q, want none", warnings)
	}
}

func TestTrustingTheGatewayWarns(t *testing.T) {
	// /proc/net/route in a container on Docker's default bridge network.
	routes := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"eth0\t00000000\t010011AC\t0003\t0\t0\t0\t00000000\t0\t0\t0\n" +
		"eth0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n"
	gateways := controlplane.DefaultGateways(routes)
	if want := []netip.Addr{netip.MustParseAddr("172.17.0.1")}; !slices.Equal(gateways, want) {
		t.Fatalf("DefaultGateways = %v, want %v", gateways, want)
	}
	if got := controlplane.DefaultGateways("not a route table"); len(got) != 0 {
		t.Fatalf("DefaultGateways of junk = %v, want none", got)
	}

	warnings := controlplane.TrustedProxyWarnings(proxiesOf("172.17.0.1/32"), nil, gateways)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "172.17.0.1, this machine's gateway") {
		t.Fatalf("trusting the gateway warned %q, want one warning naming it", warnings)
	}
	// docs/remote-access.md's network: the proxy at .2, Docker's gateway at .128.
	quiet := controlplane.TrustedProxyWarnings(proxiesOf("172.30.0.2/32"), nil, []netip.Addr{netip.MustParseAddr("172.30.0.128")})
	if len(quiet) != 0 {
		t.Fatalf("trusting a proxy on a network of its own warned %q", quiet)
	}
}
