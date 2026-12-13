package config

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

// server.trusted_proxies takes addresses and CIDRs, IPv4 and IPv6, and an
// empty list, which trusts no sender.
func TestTrustedProxiesAreAddressesAndCIDRs(t *testing.T) {
	loaded, err := LoadConfig(writeTempConfig(t, `server:
  trusted_proxies: [127.0.0.1, 10.0.0.0/8, "::1", "fd00::/8", "::ffff:192.0.2.1", 172.17.0.1/16]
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
	for addr, trusted := range map[string]bool{"127.0.0.1": true, "10.1.2.3": true, "::ffff:10.1.2.3": true, "fd00::5": true, "fe80::1%eth0": false, "192.0.2.2": false, "11.0.0.1": false} {
		if got := loaded.Server.TrustedProxies.Contains(netip.MustParseAddr(addr)); got != trusted {
			t.Errorf("Contains(%s) = %v, want %v", addr, got, trusted)
		}
	}

	loaded, err = LoadConfig(writeTempConfig(t, "server:\n  trusted_proxies: []\n"))
	if err != nil {
		t.Fatalf("an empty list: %v", err)
	}
	if len(loaded.Server.TrustedProxies) != 0 {
		t.Fatalf("an empty list loads as %v, want none", loaded.Server.TrustedProxies)
	}

	for _, bad := range []struct{ yaml, want string }{
		{"server:\n  trusted_proxies: [proxy.example.com]\n", `"proxy.example.com" is not an address`},
		{"server:\n  trusted_proxies: 127.0.0.1\n", "must be a list"},
	} {
		if _, err := LoadConfig(writeTempConfig(t, bad.yaml)); err == nil || !strings.Contains(err.Error(), "server.trusted_proxies") || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("LoadConfig(%q) = %v, want an error that names server.trusted_proxies and says %q", bad.yaml, err, bad.want)
		}
	}
}

// A public range wider than a /16 of IPv4 or a /32 of IPv6 is refused: no
// proxy needs one, and everyone in it could name any address. Two halves that
// together trust every sender are refused like the whole. A private, shared,
// loopback or link-local range may be as wide as it is.
func TestTrustedProxiesRefuseAWidePublicRange(t *testing.T) {
	for _, tc := range []struct{ list, refused string }{
		{"[0.0.0.0/0]", "0.0.0.0/0"},
		{`["::/0"]`, "::/0"},
		{"[0.0.0.0/1, 128.0.0.0/1]", "0.0.0.0/1"},
		{"[10.0.0.1, 8.0.0.0/8]", "8.0.0.0/8"},
		{"[35.191.0.0/15]", "35.191.0.0/15"},
		{"[10.0.0.0/7]", "10.0.0.0/7"},
		{`["2600::/16"]`, "2600::/16"},
		{`["fc00::/6"]`, "fc00::/6"},
	} {
		_, err := LoadConfig(writeTempConfig(t, "server:\n  trusted_proxies: "+tc.list+"\n"))
		if err == nil || !strings.Contains(err.Error(), "server.trusted_proxies: "+tc.refused+" is wider than") {
			t.Errorf("trusted_proxies %s: %v, want %s refused", tc.list, err, tc.refused)
		}
	}
	for _, list := range []string{
		"[10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16]",
		`["fc00::/7", "fe80::/10", "::1"]`,
		`[35.191.0.0/16, 130.211.0.0/22, "2001:db8::/32"]`,
	} {
		if _, err := LoadConfig(writeTempConfig(t, "server:\n  trusted_proxies: "+list+"\n")); err != nil {
			t.Errorf("trusted_proxies %s: %v, want loaded", list, err)
		}
	}
}

// An IPv4 range written as IPv6 is read as IPv4, so it matches the IPv4
// senders it names. One wider than the IPv4 addresses written as IPv6 is
// refused.
func TestTrustedProxiesReadAnIPv4RangeWrittenAsIPv6AsIPv4(t *testing.T) {
	loaded, err := LoadConfig(writeTempConfig(t, "server:\n  trusted_proxies: [\"::ffff:10.0.0.0/104\", \"::ffff:192.0.2.0/120\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := Proxies{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("192.0.2.0/24")}
	if !slices.Equal(loaded.Server.TrustedProxies, want) {
		t.Fatalf("TrustedProxies = %v, want %v", loaded.Server.TrustedProxies, want)
	}
	for _, addr := range []string{"10.1.2.3", "::ffff:10.1.2.3", "192.0.2.9"} {
		if !loaded.Server.TrustedProxies.Contains(netip.MustParseAddr(addr)) {
			t.Errorf("Contains(%s) = false, want true", addr)
		}
	}
	for list, want := range map[string]string{
		`["::ffff:0.0.0.0/96"]`: "is wider than a /16",
		`["::ffff:0:0/95"]`:     "write IPv4 ranges as IPv4",
	} {
		if _, err := LoadConfig(writeTempConfig(t, "server:\n  trusted_proxies: "+list+"\n")); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("trusted_proxies %s: %v, want an error that says %q", list, err, want)
		}
	}
}

// Behind NAT64, an IPv4 address is written in 64:ff9b::/96 or a /96 of
// 64:ff9b:1::/48. A range written so is read as the IPv4 range it carries,
// and held to the IPv4 limit, and a NAT64 address matches the IPv4 range that
// holds the address it carries. A range that holds more than one NAT64 /96, or
// part of one wider than the IPv4 addresses, is refused.
func TestTrustedProxiesReadANAT64RangeAsIPv4(t *testing.T) {
	loaded, err := LoadConfig(writeTempConfig(t, "server:\n  trusted_proxies: [\"64:ff9b::198.51.100.0/120\", \"64:ff9b:1:2::203.0.113.7\", 192.0.2.0/24]\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := Proxies{netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.7/32"), netip.MustParsePrefix("192.0.2.0/24")}
	if !slices.Equal(loaded.Server.TrustedProxies, want) {
		t.Fatalf("TrustedProxies = %v, want %v", loaded.Server.TrustedProxies, want)
	}
	for addr, trusted := range map[string]bool{
		"198.51.100.9": true, "64:ff9b::198.51.100.9": true, "64:ff9b:1::198.51.100.9": true,
		"203.0.113.7": true, "64:ff9b:1:2::203.0.113.7": true,
		"64:ff9b::192.0.2.1": true, "64:ff9b:1:ffff::192.0.2.1": true,
		"64:ff9b::198.51.101.9": false, "64:ff9b:2::198.51.100.9": false, "2001:db8::198.51.100.9": false,
	} {
		if got := loaded.Server.TrustedProxies.Contains(netip.MustParseAddr(addr)); got != trusted {
			t.Errorf("Contains(%s) = %v, want %v", addr, got, trusted)
		}
	}
	for list, want := range map[string]string{
		`["64:ff9b::/96"]`:              "is wider than a /16",
		`["64:ff9b::/111"]`:             "is wider than a /16",
		`["64:ff9b:1:2::/96"]`:          "is wider than a /16",
		`["64:ff9b:1::/48"]`:            "write IPv4 ranges as IPv4",
		`["64:ff9b::/95"]`:              "write IPv4 ranges as IPv4",
		`["64:ff9b::/32"]`:              "write IPv4 ranges as IPv4",
		`["64:ff9b:1:2::10.0.0.0/104"]`: "",
	} {
		_, err := LoadConfig(writeTempConfig(t, "server:\n  trusted_proxies: "+list+"\n"))
		if want == "" {
			if err != nil {
				t.Errorf("trusted_proxies %s: %v, want no error", list, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("trusted_proxies %s: %v, want an error that says %q", list, err, want)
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
	for _, value := range []string{"0.0.0.0/0", "10.0.0.1, ::/0", "0.0.0.0/1,128.0.0.0/1", "10.0.0.1,,10.0.0.2"} {
		t.Setenv(TrustedProxiesEnv, value)
		if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), TrustedProxiesEnv) {
			t.Errorf("LoadConfig(%s=%q) = %v, want an error that names %s", TrustedProxiesEnv, value, err, TrustedProxiesEnv)
		}
	}
}
