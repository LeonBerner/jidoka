package controlplane

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// identityAPI serves jidoka.v1.IdentityService.
type identityAPI struct{ server *Server }

// refuseSignIn is the error of a call that allowSignIn refused.
func refuseSignIn(err error) error {
	if !errors.Is(err, errTooManyAttempts) {
		return apiError(err)
	}
	coded := connect.NewError(connect.CodeResourceExhausted, err)
	coded.Meta().Set("Retry-After", retryAfter)
	return coded
}

func (a identityAPI) GetAuthStatus(ctx context.Context, request *connect.Request[jidokav1.GetAuthStatusRequest]) (*connect.Response[jidokav1.GetAuthStatusResponse], error) {
	s := a.server
	cfg := s.state().config
	r := callRequest(ctx, request)
	caller, _, err := s.authenticateRequest(r)
	response := &jidokav1.GetAuthStatusResponse{Authenticated: err == nil}
	var refusal proxyRefusal
	if errors.As(err, &refusal) {
		response.ProxyRefusal = refusal.text
	}
	// The web app asks first thing, so this is when a person the proxy names
	// signs in, as far as the audit log goes.
	if err == nil && caller.AuthMethod == authMethodProxy {
		s.audit(r, "auth.login.succeeded", caller.UserID, caller.Name, caller.UserID, "succeeded", slog.String("method", authMethodProxy))
	}
	if cfg.Auth.GitHub.Enabled {
		response.Methods = append(response.Methods, jidokav1.AuthMethod_AUTH_METHOD_GITHUB)
	}
	if cfg.Auth.TokenSigninEnabled() {
		response.Methods = append(response.Methods, jidokav1.AuthMethod_AUTH_METHOD_TOKEN)
	}
	if cfg.Auth.Proxy.Enabled() {
		response.Methods = append(response.Methods, jidokav1.AuthMethod_AUTH_METHOD_PROXY)
	}
	reply := connect.NewResponse(response)
	return reply, nil
}

func (a identityAPI) SignIn(ctx context.Context, request *connect.Request[jidokav1.SignInRequest]) (*connect.Response[jidokav1.SignInResponse], error) {
	s := a.server
	cfg := s.state().config
	r := callRequest(ctx, request)
	if err := s.allowSignIn(ctx, r); err != nil {
		return nil, refuseSignIn(err)
	}
	ip := s.clientIP(r)
	if !cfg.Auth.TokenSigninEnabled() {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("token sign-in is disabled on this instance"))
	}
	auth, err := s.identity.Authenticate(ctx, request.Msg.Token)
	if errors.Is(err, identity.ErrNotFound) {
		s.audit(r, "auth.login.denied", "", "", "token", "denied", slog.String("reason", "invalid_token"))
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid token"))
	}
	if err != nil {
		return nil, apiError(err)
	}
	deny := func(reason string, err error) error {
		s.audit(r, "auth.login.denied", auth.ID, auth.Name, "token", "denied", slog.String("reason", reason))
		return connect.NewError(connect.CodePermissionDenied, err)
	}
	if auth.Role == identity.RoleAll && publicAuthActive(cfg) {
		return nil, deny("legacy_role_all", errors.New("legacy unscoped role-less tokens are disabled on public deployments; create a typed operator token"))
	}
	if !identity.Allows(auth.Role, identity.RoleOperator) {
		return nil, deny("runner_token", errors.New("this is a runner's token; sign in with your own, from jidoka token create <your-name>"))
	}
	if !identity.AllowsScope(auth.Role, auth.Scope, identity.ScopeAll) {
		return nil, deny("insufficient_scope", fmt.Errorf("this token has scope %q and cannot sign in to the web app; sign in with your own, from jidoka token create <your-name>", auth.Scope))
	}
	secret, _, err := s.identity.CreateTokenSession(ctx, auth.ID, r.UserAgent(), ip)
	if err != nil {
		return nil, apiError(err)
	}
	reply := connect.NewResponse(&jidokav1.SignInResponse{TokenName: auth.Name})
	reply.Header().Add("Set-Cookie", s.sessionCookie(r, secret, sessionMaxAge).String())
	s.audit(r, "auth.login.succeeded", auth.ID, auth.Name, auth.ID, "succeeded", slog.String("method", "token"))
	return reply, nil
}

func (a identityAPI) SignOut(ctx context.Context, request *connect.Request[jidokav1.SignOutRequest]) (*connect.Response[jidokav1.SignOutResponse], error) {
	s := a.server
	if caller, ok := principalFromContext(ctx); ok && caller.SessionID != "" {
		_ = s.identity.RevokeSession(ctx, caller.SessionID)
	}
	reply := connect.NewResponse(&jidokav1.SignOutResponse{})
	reply.Header().Add("Set-Cookie", s.sessionCookie(callRequest(ctx, request), "", -time.Second).String())
	return reply, nil
}

func (a identityAPI) GetMe(ctx context.Context, _ *connect.Request[jidokav1.GetMeRequest]) (*connect.Response[jidokav1.GetMeResponse], error) {
	caller, ok := principalFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("a token is required"))
	}
	response := &jidokav1.GetMeResponse{
		AuthMethod: authMethods.value(caller.AuthMethod, jidokav1.AuthMethod_AUTH_METHOD_UNSPECIFIED),
		Role:       userRoles.value(caller.Role, jidokav1.UserRole_USER_ROLE_UNSPECIFIED),
		Version:    a.server.version,
	}
	if caller.Kind == "user" {
		accounts, err := a.server.identity.ForgeAccounts(ctx, caller.UserID)
		if err != nil {
			return nil, apiError(err)
		}
		response.Identity = &jidokav1.GetMeResponse_User{User: &jidokav1.Profile{
			Id:          caller.UserID,
			GithubLogin: caller.GitHubLogin,
			Name:        caller.DisplayName,
			Email:       caller.Email,
			AvatarUrl:   caller.AvatarURL,
			Accounts:    accountMessages(accounts),
		}}
	} else {
		response.Identity = &jidokav1.GetMeResponse_TokenName{TokenName: caller.Name}
	}
	reply := connect.NewResponse(response)
	return reply, nil
}

// errNoSession refuses a call that sends a token in the Authorization header to
// one that is about browser sessions.
var errNoSession = connect.NewError(connect.CodePermissionDenied, errors.New("sessions are only available to browser sessions"))

func (a identityAPI) ListMySessions(ctx context.Context, _ *connect.Request[jidokav1.ListMySessionsRequest]) (*connect.Response[jidokav1.ListMySessionsResponse], error) {
	s := a.server
	caller, ok := principalFromContext(ctx)
	if !ok || !caller.browser() {
		return nil, errNoSession
	}
	var (
		sessions []identity.Session
		err      error
	)
	if caller.UserID != "" {
		sessions, err = s.identity.ListActiveSessionsForUser(ctx, caller.UserID)
	} else {
		sessions, err = s.identity.ListActiveSessionsForToken(ctx, caller.TokenID)
	}
	if err != nil {
		return nil, apiError(err)
	}
	response := &jidokav1.ListMySessionsResponse{}
	for _, session := range sessions {
		response.Sessions = append(response.Sessions, &jidokav1.BrowserSession{
			Id:         session.ID,
			AuthMethod: authMethods.value(session.AuthMethod, jidokav1.AuthMethod_AUTH_METHOD_UNSPECIFIED),
			UserAgent:  session.UserAgent,
			IpAddress:  session.IPAddress,
			CreatedAt:  timestamp(session.CreatedAt),
			LastSeenAt: timestamp(session.LastSeenAt),
			Current:    session.ID == caller.SessionID,
		})
	}
	reply := connect.NewResponse(response)
	return reply, nil
}

func (a identityAPI) RevokeMySession(ctx context.Context, request *connect.Request[jidokav1.RevokeMySessionRequest]) (*connect.Response[jidokav1.RevokeMySessionResponse], error) {
	s := a.server
	caller, ok := principalFromContext(ctx)
	if !ok || !caller.browser() {
		return nil, errNoSession
	}
	id := request.Msg.Id
	if err := s.identity.RevokeSessionForOwner(ctx, id, caller.UserID, caller.TokenID); errors.Is(err, identity.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	} else if err != nil {
		return nil, apiError(err)
	}
	reply := connect.NewResponse(&jidokav1.RevokeMySessionResponse{})
	if id == caller.SessionID {
		reply.Header().Add("Set-Cookie", s.sessionCookie(callRequest(ctx, request), "", -time.Second).String())
	}
	return reply, nil
}

func (a identityAPI) PrepareInvite(ctx context.Context, request *connect.Request[jidokav1.PrepareInviteRequest]) (*connect.Response[jidokav1.PrepareInviteResponse], error) {
	s := a.server
	cfg := s.state().config
	r := callRequest(ctx, request)
	if err := s.allowSignIn(ctx, r); err != nil {
		return nil, refuseSignIn(err)
	}
	if !cfg.Auth.GitHub.Enabled {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("GitHub OAuth is not enabled on this instance"))
	}
	invite, err := s.identity.ValidateInviteSecret(ctx, request.Msg.Token)
	if errors.Is(err, identity.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("that invite link is invalid or has expired"))
	}
	if err != nil {
		return nil, apiError(err)
	}
	// The invite goes in an OAuth transaction cookie, so /auth/github/start picks
	// it up without ever placing the invite's secret in a URL or a log.
	cookieSecret, err := s.identity.CreateOAuthTransaction(ctx, "github", "", "", "/", invite.ID)
	if err != nil {
		return nil, apiError(err)
	}
	hint := "github:" + invite.GitHubLogin
	if invite.GitHubLogin == "" {
		hint = invite.Email
	}
	reply := connect.NewResponse(&jidokav1.PrepareInviteResponse{
		Role:       userRoles.value(invite.Role, jidokav1.UserRole_USER_ROLE_UNSPECIFIED),
		TargetHint: hint,
		StartUrl:   "/auth/github/start",
	})
	reply.Header().Add("Set-Cookie", s.oauthTransactionCookie(r, cookieSecret, identity.OAuthTransactionTTL).String())
	return reply, nil
}
