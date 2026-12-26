package controlplane

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/internal/apicall"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/identity"
)

const (
	sessionCookie = "tsune_session"
	sessionMaxAge = identity.SessionAbsoluteTTL
)

type Principal struct {
	apicall.Caller
	Kind        string // "user" or "token"
	SessionID   string
	Role        string // "admin", "member", or "viewer"
	TokenRole   string // raw token role ("", "operator", "runner", "forge")
	TokenScope  string // raw token scope ("", "run", "read")
	ForgeRead   []string
	GitHubLogin string
	Email       string
	DisplayName string
	AvatarURL   string
	ViaCookie   bool
}

func (p Principal) browser() bool {
	return p.ViaCookie || p.AuthMethod == authMethodProxy
}

type principalContextKey struct{}

func withPrincipal(ctx context.Context, p Principal) context.Context {
	return apicall.WithCaller(context.WithValue(ctx, principalContextKey{}, p), p.Caller)
}

func principalFromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalContextKey{}).(Principal)
	return p, ok
}

func isHTTPS(cfg config.Config, r *http.Request) bool {
	return strings.HasPrefix(cfg.Server.PublicURL, "https://") ||
		cfg.Server.TLSCert != "" ||
		(r != nil && r.TLS != nil)
}

type authenticator struct {
	current  *current
	identity *identity.Store
	origins  *origins
	auditLog *apicall.AuditLog
}

// cookieName gives a cookie the __Host- prefix on HTTPS, which browsers refuse
// on plain HTTP.
func cookieName(name string, cfg config.Config, r *http.Request) string {
	if isHTTPS(cfg, r) {
		return "__Host-" + name
	}
	return name
}

func readCookie(name string, cfg config.Config, r *http.Request) (string, bool) {
	cookie, err := r.Cookie(cookieName(name, cfg, r))
	if err != nil || cookie.Value == "" {
		return "", false
	}
	return cookie.Value, true
}

// A negative maxAge clears the cookie.
func (a authenticator) cookie(name string, r *http.Request, value string, maxAge time.Duration) *http.Cookie {
	cfg := a.current.state.Load().config
	return &http.Cookie{
		Name:     cookieName(name, cfg, r),
		Value:    value,
		Path:     "/",
		MaxAge:   int(maxAge.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(cfg, r),
	}
}

func publicAuthActive(cfg config.Config) bool {
	return cfg.Auth.GitHub.Enabled || isPublicNonLoopback(cfg.Server.PublicURL)
}

func hasBearerHeader(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
}

func bearerToken(r *http.Request) string {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return token
}

var (
	errInvalidToken = errors.New("invalid token")
	errLegacyToken  = errors.New("legacy unscoped role-less tokens are disabled on public deployments; create a typed operator or runner token")
)

// authenticateToken returns the token also with errLegacyToken, so the audit
// log can name it.
func (a authenticator) authenticateToken(ctx context.Context, token string) (identity.TokenAuth, int, error) {
	if token == "" {
		return identity.TokenAuth{}, http.StatusUnauthorized, errors.New("a token is required")
	}
	auth, err := a.identity.Authenticate(ctx, token)
	if errors.Is(err, identity.ErrNotFound) {
		return identity.TokenAuth{}, http.StatusUnauthorized, errInvalidToken
	}
	if err != nil {
		return identity.TokenAuth{}, http.StatusInternalServerError, err
	}
	if auth.Role == identity.RoleAll && publicAuthActive(a.current.state.Load().config) {
		return auth, http.StatusForbidden, errLegacyToken
	}
	return auth, 0, nil
}

func requireTokenRole(name, role, want string) (int, error) {
	if !identity.Allows(role, want) {
		return http.StatusForbidden, fmt.Errorf("token %q is a %s token and cannot do this; it needs a %s token", name, role, want)
	}
	return 0, nil
}

func (a authenticator) authenticateRequest(r *http.Request) (Principal, int, error) {
	cfg := a.current.state.Load().config
	if hasBearerHeader(r) {
		auth, status, err := a.authenticateToken(r.Context(), bearerToken(r))
		if err != nil {
			return Principal{}, status, err
		}
		return Principal{
			Caller:     apicall.Caller{TokenID: auth.ID, Name: auth.Name, AuthMethod: identity.AuthMethodToken},
			Kind:       "token",
			Role:       identity.ScopeToUserRole(auth.Scope),
			TokenRole:  auth.Role,
			TokenScope: auth.Scope,
			ForgeRead:  auth.ForgeRead,
			ViaCookie:  false,
		}, 0, nil
	}

	if claim, ok := proxyClaimIn(r); ok {
		return a.proxyMember(r, claim)
	}

	cookieVal, ok := readCookie(sessionCookie, cfg, r)
	if !ok {
		return Principal{}, http.StatusUnauthorized, errors.New("a token is required")
	}
	sess, err := a.identity.AuthenticateSession(r.Context(), cookieVal)
	if errors.Is(err, identity.ErrNotFound) {
		return Principal{}, http.StatusUnauthorized, errInvalidToken
	}
	if err != nil {
		return Principal{}, http.StatusInternalServerError, err
	}
	if sess.AuthMethod == identity.AuthMethodToken {
		if !cfg.Auth.TokenSigninEnabled() {
			return Principal{}, http.StatusUnauthorized, errors.New("signing in with a token is turned off; sign in with GitHub")
		}
		if sess.TokenRole == identity.RoleAll && publicAuthActive(cfg) {
			return Principal{}, http.StatusForbidden, errLegacyToken
		}
		return Principal{
			Caller:     apicall.Caller{TokenID: sess.TokenID, Name: sess.Name, AuthMethod: identity.AuthMethodToken},
			Kind:       "token",
			SessionID:  sess.SessionID,
			Role:       sess.Role,
			TokenRole:  sess.TokenRole,
			TokenScope: sess.TokenScope,
			ViaCookie:  true,
		}, 0, nil
	}
	return Principal{
		Caller:      apicall.Caller{UserID: sess.UserID, Name: sess.Name, AuthMethod: identity.AuthMethodGitHub},
		Kind:        "user",
		SessionID:   sess.SessionID,
		Role:        sess.Role,
		TokenRole:   identity.RoleOperator,
		TokenScope:  identity.RoleToScope(sess.Role),
		GitHubLogin: sess.GitHubLogin,
		Email:       sess.Email,
		DisplayName: sess.DisplayName,
		AvatarURL:   sess.AvatarURL,
		ViaCookie:   true,
	}, 0, nil
}

func authorizeForge(p Principal) (int, error) {
	if p.Kind == "token" {
		return requireTokenRole(p.Name, p.TokenRole, identity.RoleForge)
	}
	return http.StatusForbidden, errors.New("only a token from tsune token create --forge-read --for can do this")
}

func authorize(p Principal, wantScope string) (int, error) {
	if p.Kind == "token" {
		if status, err := requireTokenRole(p.Name, p.TokenRole, identity.RoleOperator); err != nil {
			return status, err
		}
		if !identity.AllowsScope(p.TokenRole, p.TokenScope, wantScope) {
			need := wantScope
			if need == identity.ScopeAll {
				need = "full"
			}
			return http.StatusForbidden, fmt.Errorf("token %q has scope %q and cannot do this; it needs %s access", p.Name, p.TokenScope, need)
		}
		return 0, nil
	}
	if !identity.AllowsScope(identity.RoleOperator, identity.RoleToScope(p.Role), wantScope) {
		return http.StatusForbidden, fmt.Errorf("role %q cannot perform this action", p.Role)
	}
	return 0, nil
}

func (s *Server) csrfMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.isCrossOrigin(r) {
			refuseRequest(w, http.StatusForbidden, connect.CodePermissionDenied, "cross-origin request blocked")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) isCrossOrigin(r *http.Request) bool {
	checked := *r
	if isCall(r.URL.Path) {
		// The standard check lets every GET, HEAD and OPTIONS pass.
		checked.Method = http.MethodPost
	}
	switch checked.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return strings.EqualFold(r.Header.Get("Origin"), "null") || s.csrf.Check(&checked) != nil
}
