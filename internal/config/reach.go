package config

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// ListenEnv, PublicURLEnv, TrustedProxyHopsEnv, GitHubSignInEnv and
// AllowTokenOnlyPublicEnv override server.listen, server.public_url,
// server.trusted_proxy_hops, auth.github.enabled and
// auth.allow_token_only_public. Together they say how people reach the control
// plane through whatever runs in front of it (a VPN, a tunnel or a reverse
// proxy) and how they sign in there, so a container can be put behind one
// without editing config.yaml. docs/remote-access.md describes them.
const (
	ListenEnv               = "JIDOKA_LISTEN"
	PublicURLEnv            = "JIDOKA_PUBLIC_URL"
	TrustedProxyHopsEnv     = "JIDOKA_TRUSTED_PROXY_HOPS"
	GitHubSignInEnv         = "JIDOKA_GITHUB_SIGNIN"
	AllowTokenOnlyPublicEnv = "JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC"
)

// applyReach takes server.listen, server.public_url and
// server.trusted_proxy_hops from the environment when it names them, and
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
	hopsFrom := "server.trusted_proxy_hops"
	if hops := strings.TrimSpace(getenv(TrustedProxyHopsEnv)); hops != "" {
		n, err := strconv.Atoi(hops)
		if err != nil {
			return Server{}, fmt.Errorf("%s must be a whole number between 0 and %d, not %q", TrustedProxyHopsEnv, MaxTrustedProxyHops, hops)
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
	if server.TrustedProxyHops < 0 || server.TrustedProxyHops > MaxTrustedProxyHops {
		return Server{}, fmt.Errorf("%s must be between 0 and %d", hopsFrom, MaxTrustedProxyHops)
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
