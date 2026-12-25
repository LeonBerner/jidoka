package controlplane

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/identity"
)

type tokenAPI struct {
	identity *identity.Store
	auditLog *apicall.AuditLog
	auth     authenticator
}

func tokenMessage(token identity.TokenInfo, current, owner string) *jidokav1.Token {
	message := &jidokav1.Token{
		Name:       token.Name,
		Role:       tokenRoles.value(token.Role, jidokav1.TokenRole_TOKEN_ROLE_UNSPECIFIED),
		Prefix:     token.Prefix,
		CreatedAt:  timestamp(token.CreatedAt),
		LastUsedAt: timestampPointer(token.LastUsedAt),
		RevokedAt:  timestampPointer(token.RevokedAt),
		Current:    token.RevokedAt == nil && token.Name == current,
		ForgeRead:  token.ForgeRead,
		Owner:      owner,
	}
	if identity.Allows(token.Role, identity.RoleOperator) {
		message.Scope = tokenScopes.value(token.Scope, jidokav1.TokenScope_TOKEN_SCOPE_UNSPECIFIED)
	}
	return message
}

func (a tokenAPI) tokenMessages(ctx context.Context, name string) (all []*jidokav1.Token, named *jidokav1.Token, err error) {
	tokens, err := a.identity.ListTokens(ctx)
	if err != nil {
		return nil, nil, err
	}
	users, err := a.identity.ListUsers(ctx)
	if err != nil {
		return nil, nil, err
	}
	logins := map[string]string{}
	for _, user := range users {
		logins[user.ID] = user.GitHubLogin()
	}
	current := ""
	if caller, ok := principalFromContext(ctx); ok && caller.Kind == "token" {
		current = caller.Name
	}
	for _, token := range tokens {
		message := tokenMessage(token, current, logins[token.OwnerID])
		all = append(all, message)
		if token.Name == name && token.RevokedAt == nil {
			named = message
		}
	}
	return all, named, nil
}

func (a tokenAPI) ListTokens(ctx context.Context, _ *connect.Request[jidokav1.ListTokensRequest]) (*connect.Response[jidokav1.ListTokensResponse], error) {
	tokens, _, err := a.tokenMessages(ctx, "")
	if err != nil {
		return nil, apicall.Error(err)
	}
	return connect.NewResponse(&jidokav1.ListTokensResponse{Tokens: tokens}), nil
}

func (a tokenAPI) CreateToken(ctx context.Context, request *connect.Request[jidokav1.CreateTokenRequest]) (*connect.Response[jidokav1.CreateTokenResponse], error) {
	msg := request.Msg
	invalid := func(message string) error { return connect.NewError(connect.CodeInvalidArgument, errors.New(message)) }
	name := strings.TrimSpace(msg.Name)
	if name == "" {
		return nil, invalid("token name is required")
	}
	if strings.Contains(name, "/") {
		return nil, invalid("token name cannot contain /")
	}
	role := ""
	switch msg.Role {
	case jidokav1.TokenRole_TOKEN_ROLE_OPERATOR:
		role = identity.RoleOperator
	case jidokav1.TokenRole_TOKEN_ROLE_RUNNER:
		role = identity.RoleRunner
	default:
		return nil, invalid("token role must be operator or runner")
	}
	scope, ok := tokenScopes.name(msg.Scope)
	switch {
	case role == identity.RoleRunner && msg.Scope != jidokav1.TokenScope_TOKEN_SCOPE_UNSPECIFIED:
		return nil, invalid("runner tokens cannot have a scope")
	case role == identity.RoleOperator && !ok:
		return nil, invalid("token scope must be read, run or full")
	}
	caller, _ := principalFromContext(ctx)
	secret, err := a.identity.CreateScopedToken(ctx, name, role, scope, caller.Maker())
	if errors.Is(err, identity.ErrTokenExists) || errors.Is(err, identity.ErrTokenNameUsed) {
		return nil, connect.NewError(connect.CodeAlreadyExists, err)
	}
	if err != nil {
		return nil, apicall.Error(err)
	}
	a.auditLog.Succeeded(ctx, request, "token.created", name)
	tokens, created, err := a.tokenMessages(ctx, name)
	if err != nil {
		return nil, apicall.Error(err)
	}
	reply := connect.NewResponse(&jidokav1.CreateTokenResponse{Secret: secret, Token: created, Tokens: tokens})
	return reply, nil
}

func (a tokenAPI) RegenerateToken(ctx context.Context, request *connect.Request[jidokav1.RegenerateTokenRequest]) (*connect.Response[jidokav1.RegenerateTokenResponse], error) {
	name := request.Msg.Name
	caller, _ := principalFromContext(ctx)
	secret, newTokenID, err := a.identity.RegenerateTokenWithID(ctx, name, caller.Maker())
	if errors.Is(err, identity.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no active token is named %q", name))
	}
	if errors.Is(err, identity.ErrForgeTokenKept) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	if err != nil {
		return nil, apicall.Error(err)
	}
	a.auditLog.Succeeded(ctx, request, "token.regenerated", name)
	var cookie string
	if caller.Kind == "token" && caller.ViaCookie && caller.Name == name {
		r := apicall.HTTPRequest(ctx, request)
		session, _, err := a.identity.CreateTokenSession(ctx, newTokenID, r.UserAgent(), a.auth.clientIP(r))
		if err != nil {
			return nil, apicall.Error(err)
		}
		cookie = a.auth.cookie(sessionCookie, r, session, sessionMaxAge).String()
	}
	tokens, regenerated, err := a.tokenMessages(ctx, name)
	if err != nil {
		return nil, apicall.Error(err)
	}
	reply := connect.NewResponse(&jidokav1.RegenerateTokenResponse{Secret: secret, Token: regenerated, Tokens: tokens})
	if cookie != "" {
		reply.Header().Add("Set-Cookie", cookie)
	}
	return reply, nil
}

func (a tokenAPI) RevokeToken(ctx context.Context, request *connect.Request[jidokav1.RevokeTokenRequest]) (*connect.Response[jidokav1.RevokeTokenResponse], error) {
	name := request.Msg.Name
	err := a.identity.RevokeToken(ctx, name)
	if errors.Is(err, identity.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no active token is named %q", name))
	}
	if err != nil {
		return nil, apicall.Error(err)
	}
	caller, _ := principalFromContext(ctx)
	a.auditLog.Succeeded(ctx, request, "token.revoked", name)
	tokens, _, err := a.tokenMessages(ctx, name)
	if err != nil {
		return nil, apicall.Error(err)
	}
	reply := connect.NewResponse(&jidokav1.RevokeTokenResponse{Tokens: tokens})
	if caller.Kind == "token" && caller.Name == name {
		reply.Header().Add("Set-Cookie", a.auth.cookie(sessionCookie, apicall.HTTPRequest(ctx, request), "", -time.Second).String())
	}
	return reply, nil
}
