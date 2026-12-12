package controlplane

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// authMethodProxy is how a member signed in through the proxy in front: by the
// header it sets on each request. No session stands behind it.
const authMethodProxy = "proxy"

// proxyClaim is who the proxy in front says sent a request: every value of
// auth.proxy.header, on a request that came from a trusted proxy with its
// secret.
type proxyClaim []string

type proxyClaimKey struct{}

// proxyHeaders takes auth.proxy.header and Jidoka-Proxy-Secret off every
// request, so no handler reads either. The header counts only on a request
// that carries the proxy's secret, and from an address in
// server.trusted_proxies when that lists any.
// The address alone proves nothing: whatever shares it connects from it too,
// such as an agent's step on the same machine, or a peer that the software in
// front forwards to loopback. A header that counts goes on in the request's
// context, for authenticateRequest. One from any other sender is dropped and
// audited, since only someone who went around the proxy sends it.
func (s *Server) proxyHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := s.state().config
		proxy := cfg.Auth.Proxy
		if !proxy.Enabled() {
			next.ServeHTTP(w, r)
			return
		}
		claim := proxyClaim(r.Header.Values(proxy.Header))
		secrets := r.Header.Values(config.ProxySecretHeader)
		if len(claim) == 0 && len(secrets) == 0 {
			next.ServeHTTP(w, r)
			return
		}
		r = r.Clone(r.Context())
		r.Header.Del(proxy.Header)
		r.Header.Del(config.ProxySecretHeader)
		if len(claim) > 0 {
			if reason := senderRefusal(cfg, r.RemoteAddr, secrets); reason != "" {
				s.audit(r, "auth.login.denied", "", "", "proxy", "denied", slog.String("method", authMethodProxy), slog.String("reason", reason))
			} else {
				r = r.WithContext(context.WithValue(r.Context(), proxyClaimKey{}, claim))
			}
		}
		next.ServeHTTP(w, r)
	})
}

// senderRefusal says why a request that names a person in auth.proxy.header
// did not come from the proxy, or "" when it did: with the proxy's secret,
// once, and from an address in server.trusted_proxies when that lists any.
// The secret alone proves the proxy, so a proxy on Jidoka's own machine can
// leave server.trusted_proxies empty, and X-Forwarded-For from loopback, which
// every local process can send, is never believed.
func senderRefusal(cfg config.Config, remoteAddr string, secrets []string) string {
	if trusted := cfg.Server.TrustedProxies; len(trusted) > 0 {
		peer, err := netip.ParseAddrPort(remoteAddr)
		if err != nil || !trusted.Contains(peer.Addr()) {
			return "untrusted_sender"
		}
	}
	if len(secrets) != 1 || !sameSecret(secrets[0], cfg.Auth.Proxy.Secret) {
		return "wrong_secret"
	}
	return ""
}

// sameSecret compares the digests of two secrets, which takes as long
// whatever was sent.
func sameSecret(sent, want string) bool {
	got, expected := sha256.Sum256([]byte(sent)), sha256.Sum256([]byte(want))
	return want != "" && subtle.ConstantTimeCompare(got[:], expected[:]) == 1
}

// proxySignInWarning warns at start when proxy sign-in takes the secret alone
// while Jidoka listens beyond loopback. That is right for a proxy on this
// machine, but a proxy on another machine should also be named in
// server.trusted_proxies, so a leaked secret is not enough from any address
// that reaches the port.
func proxySignInWarning(cfg config.Config) string {
	if !cfg.Auth.Proxy.Enabled() || len(cfg.Server.TrustedProxies) > 0 || isLoopbackListen(cfg.Server.Listen) {
		return ""
	}
	return fmt.Sprintf("auth.proxy.header takes the proxy's secret from any address, since server.trusted_proxies is empty and Jidoka listens on %s; if the proxy runs on another machine, add its address to server.trusted_proxies", cfg.Server.Listen)
}

// proxyClaimIn is the proxy's claim on r, when the proxy made one.
func proxyClaimIn(r *http.Request) (proxyClaim, bool) {
	claim, ok := r.Context().Value(proxyClaimKey{}).(proxyClaim)
	return claim, ok
}

// proxyRefusal is why Jidoka does not sign in the person the proxy named. It
// answers every call the person makes, whatever else the call carries, since
// the proxy's word is final.
type proxyRefusal struct {
	// reason is for the audit log.
	reason string
	// text is for the person.
	text string
}

func (r proxyRefusal) Error() string { return r.text }

// proxyMember is the member the proxy named in claim. A person the proxy names
// is that member or nobody: one who is not a member, or is turned off, is
// refused even when the browser also holds a session, which on a shared
// browser can be someone else's. Each refusal is audited.
func (s *Server) proxyMember(r *http.Request, claim proxyClaim) (Principal, int, error) {
	user, refusal, err := s.findProxyMember(r.Context(), s.state().config.Auth, claim)
	if err != nil {
		return Principal{}, http.StatusInternalServerError, err
	}
	if refusal.reason != "" {
		s.audit(r, "auth.login.denied", user.ID, user.GitHubLogin(), "proxy:"+claimText(claim), "denied", slog.String("method", authMethodProxy), slog.String("reason", refusal.reason))
		return Principal{}, http.StatusForbidden, refusal
	}
	name := user.GitHubLogin()
	if name == "" {
		name = user.Name
	}
	return Principal{
		Kind:        "user",
		AuthMethod:  authMethodProxy,
		UserID:      user.ID,
		Name:        name,
		Role:        user.Role,
		TokenRole:   identity.RoleOperator,
		TokenScope:  identity.RoleToScope(user.Role),
		GitHubLogin: user.GitHubLogin(),
		Email:       user.Email,
		DisplayName: user.Name,
		AvatarURL:   user.AvatarURL,
	}, 0, nil
}

// findProxyMember looks up the one member claim names by what auth.proxy.match
// says, and says why it signs in nobody when it does not name one.
func (s *Server) findProxyMember(ctx context.Context, auth config.Auth, claim proxyClaim) (identity.User, proxyRefusal, error) {
	proxy := auth.Proxy
	if len(claim) != 1 {
		return identity.User{}, proxyRefusal{"several_values", fmt.Sprintf("The proxy in front of Jidoka named %d people in %s, so Jidoka signs in nobody. The proxy must set that header, not add to it.", len(claim), proxy.Header)}, nil
	}
	value, ok := proxy.Match.Parse(claim[0])
	if !ok {
		return identity.User{}, proxyRefusal{"malformed", fmt.Sprintf("The proxy in front of Jidoka sent %q in %s, which does not name a member by their %s.", claimText(claim), proxy.Header, matchNoun[proxy.Match])}, nil
	}
	var user identity.User
	var err error
	switch proxy.Match {
	case config.MatchEmail:
		user, err = s.identity.UserByEmail(ctx, value)
	default:
		user, err = s.identity.UserByGitHubID(ctx, value)
	}
	switch {
	case errors.Is(err, identity.ErrNotFound):
		return identity.User{}, proxyRefusal{"not_a_member", notAMember(auth, value)}, nil
	case errors.Is(err, identity.ErrSeveralUsers):
		return identity.User{}, proxyRefusal{"several_members", fmt.Sprintf("More than one member of this Jidoka has the email %s, so Jidoka cannot tell which one you are. Ask an admin to turn off the member who no longer holds it.", value)}, nil
	case err != nil:
		return identity.User{}, proxyRefusal{}, err
	case user.DisabledAt != nil:
		return user, proxyRefusal{"disabled", "Your Jidoka account is turned off. Ask an admin to turn it back on."}, nil
	}
	return user, proxyRefusal{}, nil
}

// notAMember tells a person the proxy signed in as value that no member has
// it, and how they become one: an invite, accepted with GitHub, which is how
// Jidoka learns a member's GitHub user ID and email.
func notAMember(auth config.Auth, value string) string {
	text := fmt.Sprintf("The proxy in front of Jidoka signed you in as %s, and no member of this Jidoka has that %s.", value, matchNoun[auth.Proxy.Match])
	if auth.Proxy.Match == config.MatchEmail {
		text += " A member's email is the primary email of their GitHub account when they last signed in with GitHub."
	}
	switch {
	case !auth.GitHub.Enabled:
		return text + " People become members by accepting an invite with GitHub, which is turned off here."
	case auth.Proxy.Match == config.MatchEmail:
		return text + " Ask an admin for an invite, or make this your primary email on GitHub, then continue with GitHub."
	default:
		return text + " Ask an admin for an invite, then continue with GitHub."
	}
}

// matchNoun is what each match names a member by, as a person reads it.
var matchNoun = map[config.ProxyMatch]string{
	config.MatchGitHubID: "GitHub user ID",
	config.MatchEmail:    "email",
}

// claimText is the proxy's claim as the audit log and a refusal show it,
// cut short so a long header cannot flood either.
func claimText(claim proxyClaim) string {
	text := ""
	if len(claim) > 0 {
		text = claim[0]
	}
	if len(text) > 254 {
		text = text[:254]
	}
	return text
}
