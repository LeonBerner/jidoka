package config

import (
	"fmt"
	"net/netip"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/LeonBerner/tsune/internal/step/contract"
	"go.yaml.in/yaml/v3"
)

const (
	ListenEnv               = "TSUNE_LISTEN"
	PublicURLEnv            = "TSUNE_PUBLIC_URL"
	TrustedProxiesEnv       = "TSUNE_TRUSTED_PROXIES"
	GitHubSignInEnv         = "TSUNE_GITHUB_SIGNIN"
	AllowTokenOnlyPublicEnv = "TSUNE_ALLOW_TOKEN_ONLY_PUBLIC"
	GitHubHandleEnv         = "TSUNE_GITHUB_HANDLE"
	GitHubHandleSetting     = "github.handle"
)

// A request from an address outside Proxies is counted as its sender's, whatever X-Forwarded-For
// says. IPv4 prefixes are never written as IPv6.
type Proxies []netip.Prefix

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

// nat64Ranges are the ranges NAT64 and SIIT write IPv4 addresses in, in their
// last 32 bits. They are the well-known prefix and the prefix for local use of
// RFC 8215. In the second, this reads every /96 the same way.
var nat64Ranges = []netip.Prefix{
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
}

var ipv4Mapped = netip.MustParsePrefix("::ffff:0:0/96")

// Behind NAT64 every IPv4 client appears as an address in nat64Ranges, so Unmap counts it as the
// IPv4 address it carries.
func Unmap(addr netip.Addr) netip.Addr {
	addr = addr.Unmap().WithZone("")
	for _, nat64 := range nat64Ranges {
		if nat64.Contains(addr) {
			bytes := addr.As16()
			return netip.AddrFrom4([4]byte(bytes[12:]))
		}
	}
	return addr
}

func (p Proxies) Contains(addr netip.Addr) bool {
	addr = Unmap(addr)
	for _, prefix := range p {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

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

// parseProxies refuses a public range wider than a /16 of IPv4 or a /32 of IPv6. No proxy needs
// such a range, and it would let every client in it name any address.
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
		if prefix, err = proxyRange(prefix, from, entry); err != nil {
			return nil, err
		}
		proxies = append(proxies, prefix)
	}
	return proxies, nil
}

func proxyRange(prefix netip.Prefix, from, entry string) (netip.Prefix, error) {
	prefix = prefix.Masked()
	if carriesIPv4(prefix) {
		if prefix.Bits() < 96 {
			return netip.Prefix{}, fmt.Errorf("%s: %s is wider than the IPv4 addresses written as IPv6; write IPv4 ranges as IPv4", from, entry)
		}
		prefix = netip.PrefixFrom(Unmap(prefix.Addr()), prefix.Bits()-96)
	}
	if limit := publicLimit(prefix); prefix.Bits() < limit {
		return netip.Prefix{}, fmt.Errorf("%s: %s is wider than a /%d of public addresses, so anyone in it could name any address; list the addresses your proxies connect from", from, entry, limit)
	}
	return prefix, nil
}

// Check refuses the ranges that the file and the environment refuse, for a program that fills Proxies
// itself.
func (p Proxies) Check() error {
	for _, prefix := range p {
		if _, err := proxyRange(prefix, "server.trusted_proxies", prefix.String()); err != nil {
			return err
		}
	}
	return nil
}

func carriesIPv4(prefix netip.Prefix) bool {
	if prefix.Overlaps(ipv4Mapped) {
		return true
	}
	for _, nat64 := range nat64Ranges {
		if prefix.Overlaps(nat64) {
			return true
		}
	}
	return false
}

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
		if err := checkHTTPURL(server.PublicURL); err != nil {
			return Server{}, fmt.Errorf("%s %w", publicURLFrom, err)
		}
		server.PublicURL = strings.TrimRight(server.PublicURL, "/")
	}
	return server, nil
}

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

const (
	ProxyHeaderEnv = "TSUNE_PROXY_HEADER"
	ProxyMatchEnv  = "TSUNE_PROXY_MATCH"
)

const ProxySecretHeader = "Tsune-Proxy-Secret"

const MinProxySecretLength = 32

type ProxyMatch string

const (
	MatchGitHubID ProxyMatch = "github-id"
	// MatchEmail names a member by their email, as GitHub verified it when
	// they last signed in with GitHub. The proxy's sign-in decides who holds an
	// address, and can give it to someone else later.
	MatchEmail ProxyMatch = "email"
)

// Parse reads a value of auth.proxy.header as what m names a member by. It is
// false for a value that cannot name one, and for any value with a byte
// outside ASCII. The reason is that strings.ToLower folds some other letters
// into ASCII ones: İ (U+0130) into i and the Kelvin sign into k. So alİce@
// would name alice@.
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

// The header counts only on a request from server.trusted_proxies that also carries Secret in
// ProxySecretHeader. It names an existing member, and Tsune adds nobody from it.
type ProxySignIn struct {
	Header string     `yaml:"header"`
	Match  ProxyMatch `yaml:"match"`
	Secret string     `yaml:"-"`
}

func (p ProxySignIn) Enabled() bool { return p.Header != "" }

func (p ProxySignIn) Check() error {
	if err := p.checkHeader("auth.proxy.header", "auth.proxy.match"); err != nil {
		return err
	}
	if !p.Enabled() {
		return nil
	}
	if len(p.Secret) < MinProxySecretLength {
		return fmt.Errorf("auth.proxy.header needs %s, at least %d characters that the proxy sends in the %s header; make one with openssl rand -hex 32", contract.ProxySecretEnv, MinProxySecretLength, ProxySecretHeader)
	}
	return nil
}

// ownHeaders are the headers Tsune reads to decide who sent a request or
// where it came from. auth.proxy.header cannot be one, since it is removed
// from every request.
var ownHeaders = []string{"Authorization", "Cookie", "X-Forwarded-For", ProxySecretHeader}

// loginHeaders are the headers that the common proxies put the person's login
// in. A person can rename their GitHub login to a number, such as another
// member's GitHub user ID, so MatchGitHubID is refused with them.
var loginHeaders = []string{"X-Forwarded-User", "X-Auth-Request-User", "Remote-User", "X-Forwarded-Preferred-Username"}

func proxySignInFromEnv(proxy ProxySignIn, getenv func(string) string) (ProxySignIn, error) {
	headerFrom, matchFrom := "auth.proxy.header", "auth.proxy.match"
	if header := strings.TrimSpace(getenv(ProxyHeaderEnv)); header != "" {
		proxy.Header, headerFrom = header, ProxyHeaderEnv
	}
	if match := strings.TrimSpace(getenv(ProxyMatchEnv)); match != "" {
		proxy.Match, matchFrom = ProxyMatch(match), ProxyMatchEnv
	}
	proxy.Secret = strings.TrimSpace(getenv(contract.ProxySecretEnv))
	proxy.Header = strings.TrimSpace(proxy.Header)
	if err := proxy.checkHeader(headerFrom, matchFrom); err != nil {
		return ProxySignIn{}, err
	}
	proxy.Header = textproto.CanonicalMIMEHeaderKey(proxy.Header)
	return proxy, nil
}

func (p ProxySignIn) checkHeader(headerFrom, matchFrom string) error {
	if p.Header == "" {
		if p.Match != "" {
			return fmt.Errorf("%s needs auth.proxy.header, the header the proxy names the person in", matchFrom)
		}
		return nil
	}
	if strings.Trim(p.Header, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return fmt.Errorf("%s: %q is not a header name", headerFrom, p.Header)
	}
	header := textproto.CanonicalMIMEHeaderKey(p.Header)
	if slices.Contains(ownHeaders, header) {
		return fmt.Errorf("%s: Tsune reads %s for something else; name the header the proxy puts the person in", headerFrom, header)
	}
	switch p.Match {
	case "":
		return fmt.Errorf("%s needs auth.proxy.match or %s: %s when the header holds the person's GitHub user ID, %s when it holds their email", headerFrom, ProxyMatchEnv, MatchGitHubID, MatchEmail)
	case MatchGitHubID:
		if slices.Contains(loginHeaders, header) {
			return fmt.Errorf("%s: %s holds a login at the common proxies, and a person who renames their GitHub login to another member's user ID would sign in as them; use %s with the header that holds the email", matchFrom, header, MatchEmail)
		}
	case MatchEmail:
	default:
		return fmt.Errorf("%s must be %s or %s, not %q", matchFrom, MatchGitHubID, MatchEmail, p.Match)
	}
	return nil
}
