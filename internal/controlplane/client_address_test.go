package controlplane

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
)

func proxiesOf(cidrs ...string) config.Proxies {
	proxies := make(config.Proxies, 0, len(cidrs))
	for _, cidr := range cidrs {
		proxies = append(proxies, netip.MustParsePrefix(cidr))
	}
	return proxies
}

func TestARequestCountsAsTheAddressATrustedProxySaw(t *testing.T) {
	proxies := proxiesOf("10.0.0.0/24", "fd00::/8")
	// A proxy at 10.0.0.2, alone and behind a load balancer at 34.120.0.10
	// that adds its own address to X-Forwarded-For.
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
