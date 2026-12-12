package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ListenEnv, PublicURLEnv, TrustedProxiesEnv, GitHubSignInEnv and
// AllowTokenOnlyPublicEnv override server.listen, server.public_url,
// server.trusted_proxies, auth.github.enabled and
// auth.allow_token_only_public. Together they say how people reach the
// control plane through whatever runs in front of it (a VPN, a tunnel or a
// reverse proxy) and how they sign in there, so a container can be put
// behind one without editing config.yaml. docs/remote-access.md describes
// them.
const (
	ListenEnv               = "JIDOKA_LISTEN"
	PublicURLEnv            = "JIDOKA_PUBLIC_URL"
	TrustedProxiesEnv       = "JIDOKA_TRUSTED_PROXIES"
	GitHubSignInEnv         = "JIDOKA_GITHUB_SIGNIN"
	AllowTokenOnlyPublicEnv = "JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC"
)

// Proxies is server.trusted_proxies: the addresses whose X-Forwarded-For
// entries the control plane believes. A request from any other address is
// counted as its sender's, whatever the header says. IPv4 prefixes are never
// written as IPv6.
type Proxies []netip.Prefix

// privateRanges are the ranges no internet client sends from: private,
// shared, loopback and link-local. A trusted range inside one may be as wide
// as it is.
var privateRanges = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
}

// Contains reports whether addr is one of the proxies.
func (p Proxies) Contains(addr netip.Addr) bool {
	addr = addr.Unmap().WithZone("")
	for _, prefix := range p {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// UnmarshalYAML reads a list of addresses and CIDRs.
func (p *Proxies) UnmarshalYAML(node *yaml.Node) error {
	var entries []string
	if err := node.Decode(&entries); err != nil {
		return fmt.Errorf("server.trusted_proxies on line %d must be a list of addresses and CIDRs", node.Line)
	}
	proxies, err := parseProxies(entries, "server.trusted_proxies")
	if err != nil {
		return err
	}
	*p = proxies
	return nil
}

// parseProxies reads addresses and CIDRs, and writes an IPv4 range given as
// IPv6, such as ::ffff:10.0.0.0/104, as IPv4. It refuses a public range wider
// than a /16 of IPv4 or a /32 of IPv6, which no proxy needs and which would let
// every client in it name any address.
func parseProxies(entries []string, from string) (Proxies, error) {
	proxies := make(Proxies, 0, len(entries))
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			addr, addrErr := netip.ParseAddr(entry)
			if addrErr != nil {
				return nil, fmt.Errorf("%s: %q is not an address or a CIDR", from, entry)
			}
			prefix = netip.PrefixFrom(addr.WithZone(""), addr.BitLen())
		}
		if prefix.Addr().Is4In6() {
			if prefix.Bits() < 96 {
				return nil, fmt.Errorf("%s: %s is wider than the IPv4 addresses written as IPv6; write IPv4 ranges as IPv4", from, entry)
			}
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		prefix = prefix.Masked()
		if limit := publicLimit(prefix); prefix.Bits() < limit {
			return nil, fmt.Errorf("%s: %s is wider than a /%d of public addresses, so anyone in it could name any address; list the addresses your proxies connect from", from, entry, limit)
		}
		proxies = append(proxies, prefix)
	}
	return proxies, nil
}

// publicLimit is the widest prefix length a trusted range may have: none
// inside privateRanges, else /16 for IPv4 and /32 for IPv6.
func publicLimit(prefix netip.Prefix) int {
	for _, private := range privateRanges {
		if private.Bits() <= prefix.Bits() && private.Contains(prefix.Addr()) {
			return 0
		}
	}
	if prefix.Addr().Is4() {
		return 16
	}
	return 32
}

// applyReach takes server.listen, server.public_url and
// server.trusted_proxies from the environment when it names them, and checks
// public_url. An error names the setting the value came from.
func applyReach(server Server, getenv func(string) string) (Server, error) {
	if listen := strings.TrimSpace(getenv(ListenEnv)); listen != "" {
		server.Listen = listen
	}
	publicURLFrom := "server.public_url"
	if publicURL := strings.TrimSpace(getenv(PublicURLEnv)); publicURL != "" {
		server.PublicURL, publicURLFrom = publicURL, PublicURLEnv
	}
	if proxies := strings.TrimSpace(getenv(TrustedProxiesEnv)); proxies != "" {
		parsed, err := parseProxies(strings.Split(proxies, ","), TrustedProxiesEnv)
		if err != nil {
			return Server{}, err
		}
		server.TrustedProxies = parsed
	}
	server.PublicURL = strings.TrimSpace(server.PublicURL)
	if server.PublicURL != "" {
		parsed, err := url.Parse(server.PublicURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return Server{}, fmt.Errorf("%s must be an http or https URL", publicURLFrom)
		}
		server.PublicURL = strings.TrimRight(server.PublicURL, "/")
	}
	return server, nil
}

// signInFromEnv sets auth.github.enabled and auth.allow_token_only_public
// from the environment when it names them.
func signInFromEnv(auth Auth, getenv func(string) string) (Auth, error) {
	for name, setting := range map[string]*bool{
		GitHubSignInEnv:         &auth.GitHub.Enabled,
		AllowTokenOnlyPublicEnv: &auth.AllowTokenOnlyPublic,
	} {
		value := strings.TrimSpace(getenv(name))
		if value == "" {
			continue
		}
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return Auth{}, fmt.Errorf("%s must be true or false, not %q", name, value)
		}
		*setting = parsed
	}
	return auth, nil
}
