package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ListenEnv, PublicURLEnv, TrustedProxiesEnv, TrustedProxyHopsEnv,
// GitHubSignInEnv and AllowTokenOnlyPublicEnv override server.listen,
// server.public_url, server.trusted_proxies, server.trusted_proxy_hops,
// auth.github.enabled and auth.allow_token_only_public. Together they say how
// people reach the control plane through whatever runs in front of it (a VPN,
// a tunnel or a reverse proxy) and how they sign in there, so a container can
// be put behind one without editing config.yaml. docs/remote-access.md
// describes them.
const (
	ListenEnv               = "JIDOKA_LISTEN"
	PublicURLEnv            = "JIDOKA_PUBLIC_URL"
	TrustedProxiesEnv       = "JIDOKA_TRUSTED_PROXIES"
	TrustedProxyHopsEnv     = "JIDOKA_TRUSTED_PROXY_HOPS"
	GitHubSignInEnv         = "JIDOKA_GITHUB_SIGNIN"
	AllowTokenOnlyPublicEnv = "JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC"
)

// Proxies is server.trusted_proxies: the addresses whose X-Forwarded-For the
// control plane believes. A request from any other address is counted as its
// sender's, whatever the header says.
type Proxies []netip.Prefix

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

// parseProxies reads addresses and CIDRs. It refuses 0.0.0.0/0 and ::/0,
// which would let every sender name its own address.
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
			addr = addr.Unmap().WithZone("")
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		if prefix.Bits() == 0 {
			return nil, fmt.Errorf("%s: %s trusts every sender, so any request could name its own address; list the proxies in front of Jidoka", from, entry)
		}
		proxies = append(proxies, prefix.Masked())
	}
	return proxies, nil
}

// applyReach takes server.listen, server.public_url, server.trusted_proxies
// and server.trusted_proxy_hops from the environment when it names them, and
// checks public_url and trusted_proxy_hops. An error names the setting the
// value came from.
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
	hopsFrom := "server.trusted_proxy_hops"
	if hops := strings.TrimSpace(getenv(TrustedProxyHopsEnv)); hops != "" {
		n, err := strconv.Atoi(hops)
		if err != nil {
			return Server{}, fmt.Errorf("%s must be a whole number between 1 and %d, not %q", TrustedProxyHopsEnv, MaxTrustedProxyHops, hops)
		}
		server.TrustedProxyHops, hopsFrom = n, TrustedProxyHopsEnv
	}
	server.PublicURL = strings.TrimSpace(server.PublicURL)
	if server.PublicURL != "" {
		parsed, err := url.Parse(server.PublicURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return Server{}, fmt.Errorf("%s must be an http or https URL", publicURLFrom)
		}
		server.PublicURL = strings.TrimRight(server.PublicURL, "/")
	}
	if server.TrustedProxyHops == 0 {
		server.TrustedProxyHops = 1
	}
	if server.TrustedProxyHops < 1 || server.TrustedProxyHops > MaxTrustedProxyHops {
		return Server{}, fmt.Errorf("%s must be between 1 and %d", hopsFrom, MaxTrustedProxyHops)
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
