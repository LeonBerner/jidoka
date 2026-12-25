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

	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/identity"
)

const authMethodProxy = "proxy"

type proxyClaim []string

type proxyClaimKey struct{}

// No handler reads the proxy's headers. The address alone proves nothing, since
// everything that shares it connects from it too, such as an agent's step on the
// same machine.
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
				s.auditLog.Record(r, "auth.login.denied", "", "", "proxy", "denied", slog.String("method", authMethodProxy), slog.String("reason", reason))
			} else {
				r = r.WithContext(context.WithValue(r.Context(), proxyClaimKey{}, claim))
			}
		}
		next.ServeHTTP(w, r)
	})
}

// The secret alone proves the proxy. So a proxy on Jidoka's own machine can leave
// server.trusted_proxies empty, and Jidoka never believes X-Forwarded-For from
// loopback, which every local process can send.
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

// The comparison takes the same time whatever was sent.
func sameSecret(sent, want string) bool {
	got, expected := sha256.Sum256([]byte(sent)), sha256.Sum256([]byte(want))
	return want != "" && subtle.ConstantTimeCompare(got[:], expected[:]) == 1
}

func proxySignInWarning(cfg config.Config) string {
	if !cfg.Auth.Proxy.Enabled() || len(cfg.Server.TrustedProxies) > 0 || isLoopbackListen(cfg.Server.Listen) {
		return ""
	}
	return fmt.Sprintf("auth.proxy.header takes the proxy's secret from any address, since server.trusted_proxies is empty and Jidoka listens on %s; if the proxy runs on another machine, add its address to server.trusted_proxies", cfg.Server.Listen)
}

func proxyClaimIn(r *http.Request) (proxyClaim, bool) {
	claim, ok := r.Context().Value(proxyClaimKey{}).(proxyClaim)
	return claim, ok
}

// A proxyRefusal answers every call the person makes, whatever else the call
// carries.
type proxyRefusal struct {
	// reason is for the audit log.
	reason string
	// text is for the person.
	text string
}

func (r proxyRefusal) Error() string { return r.text }

// A person who is not a member, or is turned off, is refused even when the
// browser holds a session. On a shared browser, that session can be someone
// else's.
func (a authenticator) proxyMember(r *http.Request, claim proxyClaim) (Principal, int, error) {
	user, refusal, err := a.findProxyMember(r.Context(), a.current.state.Load().config.Auth, claim)
	if err != nil {
		return Principal{}, http.StatusInternalServerError, err
	}
	if refusal.reason != "" {
		a.auditLog.Record(r, "auth.login.denied", user.ID, user.GitHubLogin(), "proxy:"+claimText(claim), "denied", slog.String("method", authMethodProxy), slog.String("reason", refusal.reason))
		return Principal{}, http.StatusForbidden, refusal
	}
	return Principal{
		Caller:      apicall.Caller{UserID: user.ID, Name: memberName(user), AuthMethod: authMethodProxy},
		Kind:        "user",
		Role:        user.Role,
		TokenRole:   identity.RoleOperator,
		TokenScope:  identity.RoleToScope(user.Role),
		GitHubLogin: user.GitHubLogin(),
		Email:       user.Email,
		DisplayName: user.Name,
		AvatarURL:   user.AvatarURL,
	}, 0, nil
}

func (a authenticator) findProxyMember(ctx context.Context, auth config.Auth, claim proxyClaim) (identity.User, proxyRefusal, error) {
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
		user, err = a.identity.UserByEmail(ctx, value)
	default:
		user, err = a.identity.UserByAccount(ctx, identity.GitHubHost, value)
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

var matchNoun = map[config.ProxyMatch]string{
	config.MatchGitHubID: "GitHub user ID",
	config.MatchEmail:    "email",
}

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
