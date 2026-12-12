package config

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

// server.trusted_proxies takes addresses and CIDRs, IPv4 and IPv6, and an
// empty list, which trusts no sender. It refuses a list that trusts every
// sender.
func TestTrustedProxiesAreAddressesAndCIDRs(t *testing.T) {
	loaded, err := LoadConfig(writeTempConfig(t, `server:
  trusted_proxies: [127.0.0.1, 10.0.0.0/8, "::1", "fd00::/8", "::ffff:192.0.2.1", 172.17.0.1/16]
  trusted_proxy_hops: 2
`))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"127.0.0.1/32", "10.0.0.0/8", "::1/128", "fd00::/8", "192.0.2.1/32", "172.17.0.0/16"}
	var got []string
	for _, prefix := range loaded.Server.TrustedProxies {
		got = append(got, prefix.String())
	}
	if !slices.Equal(got, want) {
		t.Fatalf("TrustedProxies = %v, want %v", got, want)
	}
	if loaded.Server.TrustedProxyHops != 2 {
		t.Fatalf("TrustedProxyHops = %d, want 2", loaded.Server.TrustedProxyHops)
	}
	for addr, trusted := range map[string]bool{"127.0.0.1": true, "10.1.2.3": true, "::ffff:10.1.2.3": true, "fd00::5": true, "fe80::1%eth0": false, "192.0.2.2": false, "11.0.0.1": false} {
		if got := loaded.Server.TrustedProxies.Contains(netip.MustParseAddr(addr)); got != trusted {
			t.Errorf("Contains(%s) = %v, want %v", addr, got, trusted)
		}
	}

	loaded, err = LoadConfig(writeTempConfig(t, "server:\n  trusted_proxies: []\n"))
	if err != nil {
		t.Fatalf("an empty list: %v", err)
	}
	if len(loaded.Server.TrustedProxies) != 0 || loaded.Server.TrustedProxyHops != 1 {
		t.Fatalf("an empty list loads as %v with %d hops, want none with 1", loaded.Server.TrustedProxies, loaded.Server.TrustedProxyHops)
	}

	for _, bad := range []struct{ yaml, want string }{
		{"server:\n  trusted_proxies: [0.0.0.0/0]\n", "0.0.0.0/0 trusts every sender"},
		{"server:\n  trusted_proxies: [\"::/0\"]\n", "::/0 trusts every sender"},
		{"server:\n  trusted_proxies: [proxy.example.com]\n", `"proxy.example.com" is not an address`},
		{"server:\n  trusted_proxies: 127.0.0.1\n", "must be a list"},
	} {
		if _, err := LoadConfig(writeTempConfig(t, bad.yaml)); err == nil || !strings.Contains(err.Error(), "server.trusted_proxies") || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("LoadConfig(%q) = %v, want an error that names server.trusted_proxies and says %q", bad.yaml, err, bad.want)
		}
	}
}

// JIDOKA_TRUSTED_PROXIES is a comma-separated list in place of
// server.trusted_proxies, checked the same way.
func TestTheEnvironmentNamesTheTrustedProxies(t *testing.T) {
	path := writeTempConfig(t, "server:\n  trusted_proxies: [10.0.0.1]\n")
	t.Setenv(TrustedProxiesEnv, "172.17.0.1, fd00::/8")
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Proxies{netip.MustParsePrefix("172.17.0.1/32"), netip.MustParsePrefix("fd00::/8")}
	if !slices.Equal(loaded.Server.TrustedProxies, want) {
		t.Fatalf("TrustedProxies = %v, want the environment's %v", loaded.Server.TrustedProxies, want)
	}
	for _, value := range []string{"0.0.0.0/0", "10.0.0.1, ::/0", "10.0.0.1,,10.0.0.2"} {
		t.Setenv(TrustedProxiesEnv, value)
		if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), TrustedProxiesEnv) {
			t.Errorf("LoadConfig(%s=%q) = %v, want an error that names %s", TrustedProxiesEnv, value, err, TrustedProxiesEnv)
		}
	}
}
