package controlplane

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/apicall"
	"github.com/LeonBerner/tsune/internal/identity"
)

type identityAPI struct {
	current  *current
	identity *identity.Store
	auditLog *apicall.AuditLog
	auth     authenticator
	version  string
	serverID string
}

func refuseSignIn(err error) error {
	if !errors.Is(err, errTooManyAttempts) {
		return apicall.Error(err)
	}
	coded := connect.NewError(connect.CodeResourceExhausted, err)
	coded.Meta().Set("Retry-After", retryAfter)
	return coded
}

func (a identityAPI) GetAuthStatus(ctx context.Context, request *connect.Request[tsunev1.GetAuthStatusRequest]) (*connect.Response[tsunev1.GetAuthStatusResponse], error) {
	cfg := a.current.state.Load().config
	r := apicall.HTTPRequest(ctx, request)
	caller, _, err := a.auth.authenticateRequest(r)
	response := &tsunev1.GetAuthStatusResponse{Authenticated: err == nil}
	var refusal proxyRefusal
	if errors.As(err, &refusal) {
		response.ProxyRefusal = refusal.text
	}
	if err == nil && caller.AuthMethod == authMethodProxy {
		a.auditLog.Record(r, "auth.login.succeeded", caller.UserID, caller.Name, caller.UserID, "succeeded", slog.String("method", authMethodProxy))
	}
	if cfg.Auth.GitHub.Enabled {
		response.Methods = append(response.Methods, tsunev1.AuthMethod_AUTH_METHOD_GITHUB)
	}
	if cfg.Auth.TokenSigninEnabled() {
		response.Methods = append(response.Methods, tsunev1.AuthMethod_AUTH_METHOD_TOKEN)
	}
	if cfg.Auth.Proxy.Enabled() {
		response.Methods = append(response.Methods, tsunev1.AuthMethod_AUTH_METHOD_PROXY)
	}
	reply := connect.NewResponse(response)
	return reply, nil
}

func (a identityAPI) SignIn(ctx context.Context, request *connect.Request[tsunev1.SignInRequest]) (*connect.Response[tsunev1.SignInResponse], error) {
	cfg := a.current.state.Load().config
	r := apicall.HTTPRequest(ctx, request)
	if err := a.auth.allowSignIn(ctx, r); err != nil {
		return nil, refuseSignIn(err)
	}
	ip := a.auth.clientIP(r)
	if !cfg.Auth.TokenSigninEnabled() {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("token sign-in is disabled on this instance"))
	}
	auth, status, err := a.auth.authenticateToken(ctx, request.Msg.Token)
	if status == http.StatusUnauthorized {
		a.auditLog.Record(r, "auth.login.denied", "", "", "token", "denied", slog.String("reason", "invalid_token"))
		return nil, connect.NewError(connect.CodeUnauthenticated, errInvalidToken)
	}
	deny := func(reason string, err error) error {
		a.auditLog.Record(r, "auth.login.denied", auth.ID, auth.Name, "token", "denied", slog.String("reason", reason))
		return connect.NewError(connect.CodePermissionDenied, err)
	}
	if errors.Is(err, errLegacyToken) {
		return nil, deny("legacy_role_all", err)
	}
	if err != nil {
		return nil, apicall.Error(err)
	}
	if !identity.Allows(auth.Role, identity.RoleOperator) {
		return nil, deny(auth.Role+"_token", fmt.Errorf("this is a %s token; sign in with your own, from tsune token create <your-name>", auth.Role))
	}
	if !identity.AllowsScope(auth.Role, auth.Scope, identity.ScopeAll) {
		return nil, deny("insufficient_scope", fmt.Errorf("this token has scope %q and cannot sign in to the web app; sign in with your own, from tsune token create <your-name>", auth.Scope))
	}
	secret, _, err := a.identity.CreateTokenSession(ctx, auth.ID, r.UserAgent(), ip)
	if err != nil {
		return nil, apicall.Error(err)
	}
	reply := connect.NewResponse(&tsunev1.SignInResponse{TokenName: auth.Name})
	reply.Header().Add("Set-Cookie", a.auth.cookie(sessionCookie, r, secret, sessionMaxAge).String())
	a.auditLog.Record(r, "auth.login.succeeded", auth.ID, auth.Name, auth.ID, "succeeded", slog.String("method", "token"))
	return reply, nil
}

func (a identityAPI) SignOut(ctx context.Context, request *connect.Request[tsunev1.SignOutRequest]) (*connect.Response[tsunev1.SignOutResponse], error) {
	if caller, ok := principalFromContext(ctx); ok && caller.SessionID != "" {
		_ = a.identity.RevokeSession(ctx, caller.SessionID)
	}
	reply := connect.NewResponse(&tsunev1.SignOutResponse{})
	reply.Header().Add("Set-Cookie", a.auth.cookie(sessionCookie, apicall.HTTPRequest(ctx, request), "", -time.Second).String())
	return reply, nil
}

func (a identityAPI) GetMe(ctx context.Context, _ *connect.Request[tsunev1.GetMeRequest]) (*connect.Response[tsunev1.GetMeResponse], error) {
	caller, ok := principalFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("a token is required"))
	}
	response := &tsunev1.GetMeResponse{
		AuthMethod: authMethods.value(caller.AuthMethod, tsunev1.AuthMethod_AUTH_METHOD_UNSPECIFIED),
		Role:       userRoles.value(caller.Role, tsunev1.UserRole_USER_ROLE_UNSPECIFIED),
		Version:    a.version,
		ServerId:   a.serverID,
	}
	if caller.Kind == "user" {
		accounts, err := a.identity.ForgeAccounts(ctx, caller.UserID)
		if err != nil {
			return nil, apicall.Error(err)
		}
		response.Identity = &tsunev1.GetMeResponse_User{User: &tsunev1.Profile{
			Id:          caller.UserID,
			GithubLogin: caller.GitHubLogin,
			Name:        caller.DisplayName,
			Email:       caller.Email,
			AvatarUrl:   caller.AvatarURL,
			Accounts:    accountMessages(accounts),
		}}
	} else {
		response.Identity = &tsunev1.GetMeResponse_TokenName{TokenName: caller.Name}
	}
	reply := connect.NewResponse(response)
	return reply, nil
}

var errNoSession = connect.NewError(connect.CodePermissionDenied, errors.New("sessions are only available to browser sessions"))

func (a identityAPI) ListMySessions(ctx context.Context, _ *connect.Request[tsunev1.ListMySessionsRequest]) (*connect.Response[tsunev1.ListMySessionsResponse], error) {
	caller, ok := principalFromContext(ctx)
	if !ok || !caller.browser() {
		return nil, errNoSession
	}
	var (
		sessions []identity.Session
		err      error
	)
	if caller.UserID != "" {
		sessions, err = a.identity.ListActiveSessionsForUser(ctx, caller.UserID)
	} else {
		sessions, err = a.identity.ListActiveSessionsForToken(ctx, caller.TokenID)
	}
	if err != nil {
		return nil, apicall.Error(err)
	}
	response := &tsunev1.ListMySessionsResponse{}
	for _, session := range sessions {
		response.Sessions = append(response.Sessions, &tsunev1.BrowserSession{
			Id:         session.ID,
			AuthMethod: authMethods.value(session.AuthMethod, tsunev1.AuthMethod_AUTH_METHOD_UNSPECIFIED),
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

func (a identityAPI) RevokeMySession(ctx context.Context, request *connect.Request[tsunev1.RevokeMySessionRequest]) (*connect.Response[tsunev1.RevokeMySessionResponse], error) {
	caller, ok := principalFromContext(ctx)
	if !ok || !caller.browser() {
		return nil, errNoSession
	}
	id := request.Msg.Id
	if err := a.identity.RevokeSessionForOwner(ctx, id, caller.UserID, caller.TokenID); errors.Is(err, identity.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
	} else if err != nil {
		return nil, apicall.Error(err)
	}
	reply := connect.NewResponse(&tsunev1.RevokeMySessionResponse{})
	if id == caller.SessionID {
		reply.Header().Add("Set-Cookie", a.auth.cookie(sessionCookie, apicall.HTTPRequest(ctx, request), "", -time.Second).String())
	}
	return reply, nil
}

func (a identityAPI) PrepareInvite(ctx context.Context, request *connect.Request[tsunev1.PrepareInviteRequest]) (*connect.Response[tsunev1.PrepareInviteResponse], error) {
	cfg := a.current.state.Load().config
	r := apicall.HTTPRequest(ctx, request)
	if err := a.auth.allowSignIn(ctx, r); err != nil {
		return nil, refuseSignIn(err)
	}
	if !cfg.Auth.GitHub.Enabled {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("GitHub OAuth is not enabled on this instance"))
	}
	invite, err := a.identity.ValidateInviteSecret(ctx, request.Msg.Token)
	if errors.Is(err, identity.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("that invite link is invalid or has expired"))
	}
	if err != nil {
		return nil, apicall.Error(err)
	}
	// The invite's secret never goes in a URL or a log.
	cookieSecret, err := a.identity.CreateOAuthTransaction(ctx, "github", "", "", "/", invite.ID)
	if err != nil {
		return nil, apicall.Error(err)
	}
	hint := "github:" + invite.GitHubLogin
	if invite.GitHubLogin == "" {
		hint = invite.Email
	}
	reply := connect.NewResponse(&tsunev1.PrepareInviteResponse{
		Role:       userRoles.value(invite.Role, tsunev1.UserRole_USER_ROLE_UNSPECIFIED),
		TargetHint: hint,
		StartUrl:   "/auth/github/start",
	})
	reply.Header().Add("Set-Cookie", a.auth.cookie(oauthCookie, r, cookieSecret, identity.OAuthTransactionTTL).String())
	return reply, nil
}
