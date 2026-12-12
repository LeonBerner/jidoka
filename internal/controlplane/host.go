package controlplane

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
)

// loopbackHosts are the only Host names a loopback control plane answers to.
var loopbackHosts = []string{"localhost", "127.0.0.1", "[::1]"}

// isLoopbackListen reports whether listen binds only the loopback interface.
func isLoopbackListen(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		host = listen
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// isLoopbackHost reports whether a Host header names this machine's loopback
// interface: localhost, 127.0.0.1 or [::1], with or without a port.
func isLoopbackHost(host string) bool {
	name := host
	if i := strings.LastIndexByte(host, ':'); i >= 0 && !strings.HasSuffix(host, "]") {
		name = host[:i]
		if !isPort(host[i+1:]) {
			return false
		}
	}
	for _, allowed := range loopbackHosts {
		if strings.EqualFold(name, allowed) {
			return true
		}
	}
	return false
}

// publicURLHost returns the host[:port] from a configured server.public_url.
func publicURLHost(publicURL string) string {
	if publicURL == "" {
		return ""
	}
	parsed, err := url.Parse(publicURL)
	if err != nil {
		return ""
	}
	return parsed.Host
}

// isPublicNonLoopback reports whether server.public_url is configured to a
// non-loopback host.
func isPublicNonLoopback(publicURL string) bool {
	host := publicURLHost(publicURL)
	return host != "" && !isLoopbackHost(host)
}

// privateRanges hold the addresses the internet cannot reach: RFC 1918, the
// shared space mesh VPNs such as Tailscale use (RFC 6598), unique local,
// link-local and loopback.
var privateRanges = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("::1/128"),
}

// lookupTimeout bounds how long start waits for server.public_url's name.
const lookupTimeout = 2 * time.Second

// Resolver looks up the addresses a name resolves to. *net.Resolver is one.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// PublicTokenSignInWarning warns when token sign-in is all that guards a
// non-loopback server.public_url and its name resolves to an address outside
// privateRanges, as it does once a VPN publishes the name or a tunnel serves
// it. A lookup that fails or outlasts lookupTimeout says nothing, because a
// private name often has no public record.
func PublicTokenSignInWarning(ctx context.Context, cfg config.Config, resolver Resolver) string {
	publicURL, err := url.Parse(cfg.Server.PublicURL)
	if err != nil || cfg.Auth.GitHub.Enabled || !isPublicNonLoopback(cfg.Server.PublicURL) {
		return ""
	}
	host := publicURL.Hostname()
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	addresses, err := resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return ""
	}
	for _, address := range addresses {
		address = address.Unmap()
		if !slices.ContainsFunc(privateRanges, func(private netip.Prefix) bool { return private.Contains(address) }) {
			return fmt.Sprintf("token-only sign-in may be open to the internet: server.public_url's host %s resolves to the public address %s; turn on GitHub sign-in (auth.github.enabled: true or JIDOKA_GITHUB_SIGNIN=true)", host, address)
		}
	}
	return ""
}

// isPort reports whether value is a decimal TCP port number.
func isPort(value string) bool {
	if value == "" || strings.Trim(value, "0123456789") != "" {
		return false
	}
	port, err := strconv.Atoi(value)
	return err == nil && port <= 65535
}

// loopbackHostOnly refuses requests whose Host header is not a loopback name
// (or the configured server.public_url host, so a local reverse proxy such as
// Caddy or nginx can forward traffic to a loopback listener).
func loopbackHostOnly(allowedPublicHost string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHost(r.Host) && (allowedPublicHost == "" || !strings.EqualFold(r.Host, allowedPublicHost)) {
			http.Error(w, "misdirected request: this control plane only answers to localhost, 127.0.0.1 or [::1]", http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// canonicalHostOnly enforces that browser requests on a public deployment
// arrive on the canonical server.public_url host so another name for the same
// address cannot break __Host- OAuth cookies. GET /healthz, loopback hosts
// (used by local CLI commands such as jidoka reload even on wildcard
// listeners), and bearer-authenticated API calls are exempt.
func canonicalHostOnly(publicURL string, next http.Handler) http.Handler {
	canonicalHost := publicURLHost(publicURL)
	if canonicalHost == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		if strings.EqualFold(r.Host, canonicalHost) || isLoopbackHost(r.Host) {
			next.ServeHTTP(w, r)
			return
		}
		isAPI := strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/jidoka/") || r.URL.Path == "/mcp"
		if isAPI && hasBearerHeader(r) {
			next.ServeHTTP(w, r)
			return
		}
		// Redirect plain browser navigations (GET/HEAD) on the SPA root or
		// /auth/github/start to the canonical URL; reject callbacks and API
		// requests with 421 Misdirected Request.
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
			!isAPI &&
			r.URL.Path != "/auth/github/callback" {
			target := strings.TrimRight(publicURL, "/") + r.URL.RequestURI()
			http.Redirect(w, r, target, http.StatusTemporaryRedirect)
			return
		}
		http.Error(w, "misdirected request: use the canonical server.public_url host", http.StatusMisdirectedRequest)
	})
}
