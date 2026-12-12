package config

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// PublicURLEnv, TrustedProxyHopsEnv and AllowTokenOnlyPublicEnv override
// server.public_url, server.trusted_proxy_hops and auth.allow_token_only_public.
// Together they say how people reach the control plane through whatever runs
// in front of it (a VPN, a tunnel or a reverse proxy), so a container can be
// put behind one without editing config.yaml. docs/remote-access.md describes
// them.
const (
	PublicURLEnv            = "JIDOKA_PUBLIC_URL"
	TrustedProxyHopsEnv     = "JIDOKA_TRUSTED_PROXY_HOPS"
	AllowTokenOnlyPublicEnv = "JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC"
)

// applyReach takes server.public_url and server.trusted_proxy_hops from the
// environment when it names them, and checks both.
func applyReach(server Server, getenv func(string) string) (Server, error) {
	if getenv != nil {
		if publicURL := strings.TrimSpace(getenv(PublicURLEnv)); publicURL != "" {
			server.PublicURL = publicURL
		}
		if hops := strings.TrimSpace(getenv(TrustedProxyHopsEnv)); hops != "" {
			n, err := strconv.Atoi(hops)
			if err != nil {
				return Server{}, fmt.Errorf("%s must be a whole number between 0 and %d, not %q", TrustedProxyHopsEnv, MaxTrustedProxyHops, hops)
			}
			server.TrustedProxyHops = n
		}
	}
	server.PublicURL = strings.TrimSpace(server.PublicURL)
	if server.PublicURL != "" {
		parsed, err := url.Parse(server.PublicURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return Server{}, errors.New("public_url must be an http or https URL")
		}
		server.PublicURL = strings.TrimRight(server.PublicURL, "/")
	}
	if server.TrustedProxyHops < 0 || server.TrustedProxyHops > MaxTrustedProxyHops {
		return Server{}, fmt.Errorf("server.trusted_proxy_hops must be between 0 and %d", MaxTrustedProxyHops)
	}
	return server, nil
}

// tokenOnlyPublicFromEnv sets auth.allow_token_only_public from the
// environment when it names it.
func tokenOnlyPublicFromEnv(auth Auth, getenv func(string) string) (Auth, error) {
	allow := strings.TrimSpace(getenv(AllowTokenOnlyPublicEnv))
	if allow == "" {
		return auth, nil
	}
	value, err := strconv.ParseBool(allow)
	if err != nil {
		return Auth{}, fmt.Errorf("%s must be true or false, not %q", AllowTokenOnlyPublicEnv, allow)
	}
	auth.AllowTokenOnlyPublic = value
	return auth, nil
}
