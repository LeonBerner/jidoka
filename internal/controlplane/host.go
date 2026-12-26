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

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/config"
)

var loopbackHosts = []string{"localhost", "127.0.0.1", "[::1]"}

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

func withoutPort(host string) (string, bool) {
	i := strings.LastIndexByte(host, ':')
	if i < 0 || strings.HasSuffix(host, "]") {
		return host, host != ""
	}
	return host[:i], i > 0 && isPort(host[i+1:])
}

func isLoopbackHost(host string) bool {
	name, ok := withoutPort(host)
	return ok && slices.ContainsFunc(loopbackHosts, func(allowed string) bool { return strings.EqualFold(name, allowed) })
}

func isIPAddress(host string) bool {
	name, ok := withoutPort(host)
	return ok && net.ParseIP(strings.Trim(name, "[]")) != nil
}

func haveSameName(host, other string) bool {
	name, ok := withoutPort(host)
	otherName, otherOK := withoutPort(other)
	return ok && otherOK && strings.EqualFold(name, otherName)
}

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

func isPublicNonLoopback(publicURL string) bool {
	host := publicURLHost(publicURL)
	return host != "" && !isLoopbackHost(host)
}

// privateRanges include the shared space that mesh VPNs such as Tailscale use
// (RFC 6598).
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

const lookupTimeout = 2 * time.Second

type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// A lookup that fails or outlasts lookupTimeout gives no warning, because a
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
			return fmt.Sprintf("token-only sign-in may be open to the internet: server.public_url's host %s resolves to the public address %s; turn on GitHub sign-in (auth.github.enabled: true or TSUNE_GITHUB_SIGNIN=true)", host, address)
		}
	}
	return ""
}

func isPort(value string) bool {
	if value == "" || strings.Trim(value, "0123456789") != "" {
		return false
	}
	port, err := strconv.Atoi(value)
	return err == nil && port <= 65535
}

// The configured server.public_url host passes as well, so a local reverse
// proxy such as Caddy or nginx can forward traffic to a loopback listener.
func loopbackHostOnly(allowedPublicHost string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHost(r.Host) && (allowedPublicHost == "" || !strings.EqualFold(r.Host, allowedPublicHost)) {
			refuseRequest(w, http.StatusMisdirectedRequest, connect.CodeUnknown, "misdirected request: this control plane answers only to localhost, 127.0.0.1, [::1] or the host of server.public_url")
			return
		}
		next.ServeHTTP(w, r)
	})
}

const getServerPath = "/api" + tsunev1connect.ServerServiceGetServerProcedure

// Another name for the same address would break the __Host- OAuth cookies. A call that needs no
// cookie also passes at an IP address, because DNS rebinding needs a name.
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
		isAPI := strings.HasPrefix(r.URL.Path, "/api/")
		needsNoCookie := hasBearerHeader(r) || r.URL.Path == getServerPath
		if isAPI && needsNoCookie && (haveSameName(r.Host, canonicalHost) || isIPAddress(r.Host)) {
			next.ServeHTTP(w, r)
			return
		}
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
			!isAPI &&
			r.URL.Path != "/auth/github/callback" {
			target := strings.TrimRight(publicURL, "/") + r.URL.RequestURI()
			http.Redirect(w, r, target, http.StatusTemporaryRedirect)
			return
		}
		refuseRequest(w, http.StatusMisdirectedRequest, connect.CodeUnknown, "misdirected request: use the host of server.public_url, or an IP address with a token")
	})
}

func refuseRequest(w http.ResponseWriter, status int, code connect.Code, message string) {
	writeJSON(w, status, map[string]string{"code": code.String(), "message": message})
}
