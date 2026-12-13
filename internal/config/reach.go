package config

import (
	"fmt"
	"net/netip"
	"net/textproto"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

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

// nat64Ranges are the prefixes in which NAT64 and SIIT write every IPv4
// address on the internet as IPv6: the well-known prefix of RFC 6052 and the
// local-use prefix of RFC 8215. The IPv4 address is the last 32 bits, as in a
// /96, the length operators use.
var nat64Ranges = []netip.Prefix{
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
}

// ClientAddr returns addr without its zone, and as the IPv4 address it carries
// when it is IPv4-mapped or inside a NAT64 prefix, so that an IPv4 client
// counts as itself however it reached the control plane.
func ClientAddr(addr netip.Addr) netip.Addr {
	addr = addr.Unmap().WithZone("")
	if inNAT64(addr) {
		return carriedIPv4(addr)
	}
	return addr
}

// inNAT64 reports whether addr is inside a NAT64 prefix.
func inNAT64(addr netip.Addr) bool {
	for _, nat64 := range nat64Ranges {
		if nat64.Contains(addr) {
			return true
		}
	}
	return false
}

// carriedIPv4 is the IPv4 address in the last 32 bits of an IPv6 address.
func carriedIPv4(addr netip.Addr) netip.Addr {
	bytes := addr.As16()
	return netip.AddrFrom4([4]byte(bytes[12:]))
}

// Contains reports whether addr is one of the proxies.
func (p Proxies) Contains(addr netip.Addr) bool {
	addr = ClientAddr(addr)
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
// IPv6, such as ::ffff:10.0.0.0/104 or 64:ff9b::10.0.0.0/104 behind NAT64, as
// IPv4. It refuses a range that holds a whole NAT64 prefix, which holds every
// IPv4 address, and a public range wider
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
		if overlapsNAT64(prefix) {
			if prefix.Bits() < 96 {
				return nil, fmt.Errorf("%s: %s is wider than the IPv4 addresses NAT64 writes as IPv6 in 64:ff9b::/96 and 64:ff9b:1::/48, so it holds every IPv4 address; write IPv4 ranges as IPv4", from, entry)
			}
			prefix = netip.PrefixFrom(carriedIPv4(prefix.Addr()), prefix.Bits()-96)
		}
		prefix = prefix.Masked()
		if limit := publicLimit(prefix); prefix.Bits() < limit {
			return nil, fmt.Errorf("%s: %s is wider than a /%d of public addresses, so anyone in it could name any address; list the addresses your proxies connect from", from, entry, limit)
		}
		proxies = append(proxies, prefix)
	}
	return proxies, nil
}

// overlapsNAT64 reports whether prefix shares an address with a NAT64 prefix.
func overlapsNAT64(prefix netip.Prefix) bool {
	for _, nat64 := range nat64Ranges {
		if nat64.Overlaps(prefix) {
			return true
		}
	}
	return false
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

// signInFromEnv sets auth.github.enabled, auth.allow_token_only_public and
// auth.proxy from the environment when it names them, and checks auth.proxy.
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
	proxy, err := proxySignInFromEnv(auth.Proxy, getenv)
	if err != nil {
		return Auth{}, err
	}
	auth.Proxy = proxy
	return auth, nil
}

// ProxyHeaderEnv, ProxyMatchEnv and ProxySecretEnv set auth.proxy: the header
// in which the proxy in front names the person it signed in, what it names them
// by, and the secret the proxy proves itself with. The secret comes only from
// the environment.
const (
	ProxyHeaderEnv = "JIDOKA_PROXY_HEADER"
	ProxyMatchEnv  = "JIDOKA_PROXY_MATCH"
	ProxySecretEnv = "JIDOKA_PROXY_SECRET"
)

// ProxySecretHeader is the header in which the proxy sends JIDOKA_PROXY_SECRET.
const ProxySecretHeader = "Jidoka-Proxy-Secret"

// MinProxySecretLength is the fewest characters JIDOKA_PROXY_SECRET may have.
const MinProxySecretLength = 32

// ProxyMatch is what auth.proxy.header names a member by.
type ProxyMatch string

const (
	// MatchGitHubID names a member by their GitHub user ID, which they keep
	// when they change their login and which nobody else is ever given.
	MatchGitHubID ProxyMatch = "github-id"
	// MatchEmail names a member by their email, as GitHub verified it when
	// they last signed in with GitHub. The proxy's sign-in decides who holds an
	// address, and can give it to someone else later.
	MatchEmail ProxyMatch = "email"
)

// Parse reads a value of auth.proxy.header as what m names a member by. It is
// false for a value that cannot name one, and for any value with a byte
// outside ASCII: strings.ToLower folds some other letters into ASCII ones,
// İ (U+0130) into i and the Kelvin sign into k, so alİce@ would name alice@.
func (m ProxyMatch) Parse(value string) (string, bool) {
	for i := range len(value) {
		if value[i] >= utf8.RuneSelf {
			return "", false
		}
	}
	value = strings.TrimSpace(value)
	switch m {
	case MatchGitHubID:
		return value, isUserID(value)
	case MatchEmail:
		value = strings.ToLower(value)
		local, domain, ok := strings.Cut(value, "@")
		return value, ok && local != "" && domain != "" && !strings.Contains(domain, "@") &&
			len(value) <= 254 && !strings.ContainsAny(value, " \t\r\n,;<>\"")
	}
	return "", false
}

// ProxySignIn is auth.proxy: members sign in from a header that the proxy in
// front of Jidoka sets for the person it signed in. The header counts only on
// a request from an address in server.trusted_proxies that also carries Secret
// in ProxySecretHeader. It names an existing member; nobody is added from it.
type ProxySignIn struct {
	// Header is the header that names the person, such as X-Forwarded-Email.
	// Empty turns proxy sign-in off.
	Header string `yaml:"header"`
	// Match is what Header names a member by: MatchGitHubID or MatchEmail.
	// Header needs it.
	Match ProxyMatch `yaml:"match"`
	// Secret is JIDOKA_PROXY_SECRET. It is never read from the file.
	Secret string `yaml:"-"`
}

// Enabled reports whether members sign in from the proxy's header.
func (p ProxySignIn) Enabled() bool { return p.Header != "" }

// Check reports why the control plane cannot take the proxy's header: the
// secret is missing or short. Only the control plane
// calls it, so CLI commands work without the secret.
func (p ProxySignIn) Check() error {
	if !p.Enabled() {
		return nil
	}
	if len(p.Secret) < MinProxySecretLength {
		return fmt.Errorf("auth.proxy.header needs %s, at least %d characters that the proxy sends in the %s header; make one with openssl rand -hex 32", ProxySecretEnv, MinProxySecretLength, ProxySecretHeader)
	}
	return nil
}

// ownHeaders are the headers Jidoka reads to decide who sent a request or
// where it came from. auth.proxy.header cannot be one, since it is removed
// from every request.
var ownHeaders = []string{"Authorization", "Cookie", "X-Forwarded-For", ProxySecretHeader}

// loginHeaders are the headers that the common proxies put the person's login
// in. A person can rename their GitHub login to a number, such as another
// member's GitHub user ID, so MatchGitHubID is refused with them.
var loginHeaders = []string{"X-Forwarded-User", "X-Auth-Request-User", "Remote-User", "X-Forwarded-Preferred-Username"}

// proxySignInFromEnv takes auth.proxy from the environment where it names it,
// and checks the header's name and the match.
func proxySignInFromEnv(proxy ProxySignIn, getenv func(string) string) (ProxySignIn, error) {
	headerFrom, matchFrom := "auth.proxy.header", "auth.proxy.match"
	if header := strings.TrimSpace(getenv(ProxyHeaderEnv)); header != "" {
		proxy.Header, headerFrom = header, ProxyHeaderEnv
	}
	if match := strings.TrimSpace(getenv(ProxyMatchEnv)); match != "" {
		proxy.Match, matchFrom = ProxyMatch(match), ProxyMatchEnv
	}
	proxy.Secret = strings.TrimSpace(getenv(ProxySecretEnv))
	proxy.Header = strings.TrimSpace(proxy.Header)
	if proxy.Header == "" {
		if proxy.Match != "" {
			return ProxySignIn{}, fmt.Errorf("%s needs auth.proxy.header, the header the proxy names the person in", matchFrom)
		}
		return proxy, nil
	}
	if strings.Trim(proxy.Header, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return ProxySignIn{}, fmt.Errorf("%s: %q is not a header name", headerFrom, proxy.Header)
	}
	proxy.Header = textproto.CanonicalMIMEHeaderKey(proxy.Header)
	if slices.Contains(ownHeaders, proxy.Header) {
		return ProxySignIn{}, fmt.Errorf("%s: Jidoka reads %s for something else; name the header the proxy puts the person in", headerFrom, proxy.Header)
	}
	switch proxy.Match {
	case "":
		return ProxySignIn{}, fmt.Errorf("%s needs auth.proxy.match or %s: %s when the header holds the person's GitHub user ID, %s when it holds their email", headerFrom, ProxyMatchEnv, MatchGitHubID, MatchEmail)
	case MatchGitHubID:
		if slices.Contains(loginHeaders, proxy.Header) {
			return ProxySignIn{}, fmt.Errorf("%s: %s holds a login at the common proxies, and a person who renames their GitHub login to another member's user ID would sign in as them; use %s with the header that holds the email", matchFrom, proxy.Header, MatchEmail)
		}
	case MatchEmail:
	default:
		return ProxySignIn{}, fmt.Errorf("%s must be %s or %s, not %q", matchFrom, MatchGitHubID, MatchEmail, proxy.Match)
	}
	return proxy, nil
}
