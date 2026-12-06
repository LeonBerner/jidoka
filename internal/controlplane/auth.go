package controlplane

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/identity"
)

const (
	sessionCookie       = "jidoka_session"
	secureSessionCookie = "__Host-jidoka_session"
	sessionMaxAge       = identity.SessionAbsoluteTTL
)

type authenticatedHandler func(w http.ResponseWriter, r *http.Request, tokenName string)

// Principal describes the authenticated caller attached to a request context.
type Principal struct {
	Kind        string // "user" or "token"
	AuthMethod  string // "github" or "token"
	UserID      string
	TokenID     string
	SessionID   string
	Name        string
	Role        string // "admin", "member", or "viewer"
	TokenRole   string // raw token role ("", "operator", "runner")
	TokenScope  string // raw token scope ("", "run", "read")
	GitHubLogin string
	Email       string
	DisplayName string
	AvatarURL   string
	ViaCookie   bool
}

type principalContextKey struct{}

func withPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, p)
}

func principalFromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalContextKey{}).(Principal)
	return p, ok
}

// isHTTPS reports whether the deployment serves HTTPS externally (via
// server.public_url, native TLS config, or a TLS listener).
func isHTTPS(cfg config.Config, r *http.Request) bool {
	return strings.HasPrefix(cfg.Server.PublicURL, "https://") ||
		cfg.Server.TLSCert != "" ||
		(r != nil && r.TLS != nil)
}

// sessionCookieName returns __Host-jidoka_session over HTTPS and
// jidoka_session over plain HTTP.
func sessionCookieName(cfg config.Config, r *http.Request) string {
	if isHTTPS(cfg, r) {
		return secureSessionCookie
	}
	return sessionCookie
}

// publicAuthActive reports whether public-instance hardening rules (such as
// rejecting legacy RoleAll tokens) are active.
func publicAuthActive(cfg config.Config) bool {
	return cfg.Auth.GitHub.Enabled || isPublicNonLoopback(cfg.Server.PublicURL)
}

// hasBearerHeader reports whether the request carries an Authorization: Bearer
// header. Requests with a Bearer header never fall back to session cookies.
func hasBearerHeader(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// bearerToken reads the bearer token from the Authorization header.
func bearerToken(r *http.Request) string {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return token
}

func readSessionCookie(cfg config.Config, r *http.Request) (string, bool) {
	cookie, err := r.Cookie(sessionCookieName(cfg, r))
	if err != nil || cookie.Value == "" {
		return "", false
	}
	return cookie.Value, true
}

func (s *Server) authenticateRequest(r *http.Request) (Principal, int, error) {
	cfg := s.state().config
	public := publicAuthActive(cfg)

	if hasBearerHeader(r) {
		token := bearerToken(r)
		if token == "" {
			return Principal{}, http.StatusUnauthorized, errors.New("a token is required")
		}
		auth, err := s.identity.Authenticate(r.Context(), token)
		if errors.Is(err, identity.ErrNotFound) {
			return Principal{}, http.StatusUnauthorized, errors.New("invalid token")
		}
		if err != nil {
			return Principal{}, http.StatusInternalServerError, err
		}
		if auth.Role == identity.RoleAll && public {
			return Principal{}, http.StatusForbidden, errors.New("legacy unscoped role-less tokens are disabled on public deployments; create a typed operator or runner token")
		}
		return Principal{
			Kind:       "token",
			AuthMethod: identity.AuthMethodToken,
			TokenID:    auth.ID,
			Name:       auth.Name,
			Role:       identity.ScopeToUserRole(auth.Scope),
			TokenRole:  auth.Role,
			TokenScope: auth.Scope,
			ViaCookie:  false,
		}, 0, nil
	}

	cookieVal, ok := readSessionCookie(cfg, r)
	if !ok {
		return Principal{}, http.StatusUnauthorized, errors.New("a token is required")
	}
	sess, err := s.identity.AuthenticateSession(r.Context(), cookieVal)
	if errors.Is(err, identity.ErrNotFound) {
		return Principal{}, http.StatusUnauthorized, errors.New("invalid token")
	}
	if err != nil {
		return Principal{}, http.StatusInternalServerError, err
	}
	if sess.AuthMethod == identity.AuthMethodToken {
		if sess.TokenRole == identity.RoleAll && public {
			return Principal{}, http.StatusForbidden, errors.New("legacy unscoped role-less tokens are disabled on public deployments; create a typed operator or runner token")
		}
		return Principal{
			Kind:       "token",
			AuthMethod: identity.AuthMethodToken,
			TokenID:    sess.TokenID,
			SessionID:  sess.SessionID,
			Name:       sess.Name,
			Role:       sess.Role,
			TokenRole:  sess.TokenRole,
			TokenScope: sess.TokenScope,
			ViaCookie:  true,
		}, 0, nil
	}
	return Principal{
		Kind:        "user",
		AuthMethod:  identity.AuthMethodGitHub,
		UserID:      sess.UserID,
		SessionID:   sess.SessionID,
		Name:        sess.Name,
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

// authorize checks that an authenticated caller holds at least wantScope. It
// returns the HTTP status to refuse with and why when the caller does not.
func authorize(p Principal, wantScope string) (int, error) {
	if p.Kind == "token" {
		if !identity.Allows(p.TokenRole, identity.RoleOperator) {
			return http.StatusForbidden, fmt.Errorf("token %q is a %s token and cannot do this; it needs a %s token", p.Name, p.TokenRole, identity.RoleOperator)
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

// requireRunner lets a runner's bearer token through. Session cookies are
// ignored on runner endpoints so human sessions can never act as runners.
func (s *Server) requireRunner(next authenticatedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			writeError(w, http.StatusUnauthorized, errors.New("a bearer token is required"))
			return
		}
		auth, err := s.identity.Authenticate(r.Context(), token)
		if errors.Is(err, identity.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, errors.New("invalid token"))
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if auth.Role == identity.RoleAll && publicAuthActive(s.state().config) {
			writeError(w, http.StatusForbidden, errors.New("legacy unscoped role-less tokens are disabled on public deployments; create a typed runner token"))
			return
		}
		if !identity.Allows(auth.Role, identity.RoleRunner) {
			writeError(w, http.StatusForbidden, fmt.Errorf("token %q is a %s token and cannot do this; it needs a %s token", auth.Name, auth.Role, identity.RoleRunner))
			return
		}
		next(w, r, auth.Name)
	}
}

// csrfMiddleware enforces Go stdlib net/http.CrossOriginProtection (plus
// explicit Origin: null rejection) on all non-safe requests that are not
// strictly authenticated via Authorization: Bearer.
func (s *Server) csrfMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if hasBearerHeader(r) {
			next.ServeHTTP(w, r)
			return
		}
		if strings.EqualFold(strings.TrimSpace(r.Header.Get("Origin")), "null") {
			writeError(w, http.StatusForbidden, errors.New("cross-origin request blocked"))
			return
		}
		if err := s.csrf.Check(r); err != nil {
			writeError(w, http.StatusForbidden, errors.New("cross-origin request blocked"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// sessionCookie is the cookie that holds a browser session. A negative maxAge
// clears it.
func (s *Server) sessionCookie(r *http.Request, value string, maxAge time.Duration) *http.Cookie {
	cfg := s.state().config
	return &http.Cookie{
		Name:     sessionCookieName(cfg, r),
		Value:    value,
		Path:     "/",
		MaxAge:   int(maxAge.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(cfg, r),
	}
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, value string, maxAge time.Duration) {
	http.SetCookie(w, s.sessionCookie(r, value, maxAge))
}
