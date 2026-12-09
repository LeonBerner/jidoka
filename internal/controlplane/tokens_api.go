package controlplane

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// tokenAPI serves jidoka.v1.TokenService.
type tokenAPI struct{ server *Server }

// tokenMessage is a token as the API shows it. current is the name of the token
// that made the call, or empty when a person did.
func tokenMessage(token identity.TokenInfo, current string) *jidokav1.Token {
	message := &jidokav1.Token{
		Name:       token.Name,
		Role:       tokenRoles.value(token.Role, jidokav1.TokenRole_TOKEN_ROLE_UNSPECIFIED),
		Prefix:     token.Prefix,
		CreatedAt:  timestamp(token.CreatedAt),
		LastUsedAt: timestampPointer(token.LastUsedAt),
		RevokedAt:  timestampPointer(token.RevokedAt),
		Current:    token.RevokedAt == nil && token.Name == current,
	}
	if token.Role != identity.RoleRunner {
		message.Scope = tokenScopes.value(token.Scope, jidokav1.TokenScope_TOKEN_SCOPE_UNSPECIFIED)
	}
	return message
}

// tokenMessages is every token, and the active one with name among them.
func (s *Server) tokenMessages(ctx context.Context, name string) (all []*jidokav1.Token, named *jidokav1.Token, err error) {
	tokens, err := s.identity.ListTokens(ctx)
	if err != nil {
		return nil, nil, err
	}
	current := ""
	if caller, ok := principalFromContext(ctx); ok && caller.Kind == "token" {
		current = caller.Name
	}
	for _, token := range tokens {
		message := tokenMessage(token, current)
		all = append(all, message)
		if token.Name == name && token.RevokedAt == nil {
			named = message
		}
	}
	return all, named, nil
}

func (a tokenAPI) ListTokens(ctx context.Context, _ *connect.Request[jidokav1.ListTokensRequest]) (*connect.Response[jidokav1.ListTokensResponse], error) {
	tokens, _, err := a.server.tokenMessages(ctx, "")
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.ListTokensResponse{Tokens: tokens}), nil
}

func (a tokenAPI) CreateToken(ctx context.Context, request *connect.Request[jidokav1.CreateTokenRequest]) (*connect.Response[jidokav1.CreateTokenResponse], error) {
	s, msg := a.server, request.Msg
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
	secret, err := s.identity.CreateScopedToken(ctx, name, role, scope)
	if errors.Is(err, identity.ErrTokenExists) || errors.Is(err, identity.ErrTokenNameUsed) {
		return nil, connect.NewError(connect.CodeAlreadyExists, err)
	}
	if err != nil {
		return nil, apiError(err)
	}
	caller, _ := principalFromContext(ctx)
	fmt.Fprintf(s.log, "jidoka: %s created %s token %q from the web app\n", caller.Name, role, name)
	s.auditAPI(ctx, request, "token.created", name)
	tokens, created, err := s.tokenMessages(ctx, name)
	if err != nil {
		return nil, apiError(err)
	}
	reply := connect.NewResponse(&jidokav1.CreateTokenResponse{Secret: secret, Token: created, Tokens: tokens})
	noStore(reply.Header())
	return reply, nil
}

func (a tokenAPI) RegenerateToken(ctx context.Context, request *connect.Request[jidokav1.RegenerateTokenRequest]) (*connect.Response[jidokav1.RegenerateTokenResponse], error) {
	s := a.server
	name := request.Msg.Name
	secret, newTokenID, err := s.identity.RegenerateTokenWithID(ctx, name)
	if errors.Is(err, identity.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no active token is named %q", name))
	}
	if err != nil {
		return nil, apiError(err)
	}
	caller, _ := principalFromContext(ctx)
	fmt.Fprintf(s.log, "jidoka: %s regenerated token %q from the web app\n", caller.Name, name)
	s.auditAPI(ctx, request, "token.regenerated", name)
	// The browser that signed in as this token holds a session for its old
	// secret, so it moves to a session for the new one.
	var cookie string
	if caller.Kind == "token" && caller.ViaCookie && caller.Name == name {
		r := callRequest(ctx, request)
		session, _, err := s.identity.CreateTokenSession(ctx, newTokenID, r.UserAgent(), clientIP(r, s.state().config.Server.TrustedProxyHops))
		if err != nil {
			return nil, apiError(err)
		}
		cookie = s.sessionCookie(r, session, sessionMaxAge).String()
	}
	tokens, regenerated, err := s.tokenMessages(ctx, name)
	if err != nil {
		return nil, apiError(err)
	}
	reply := connect.NewResponse(&jidokav1.RegenerateTokenResponse{Secret: secret, Token: regenerated, Tokens: tokens})
	if cookie != "" {
		reply.Header().Add("Set-Cookie", cookie)
	}
	noStore(reply.Header())
	return reply, nil
}

func (a tokenAPI) RevokeToken(ctx context.Context, request *connect.Request[jidokav1.RevokeTokenRequest]) (*connect.Response[jidokav1.RevokeTokenResponse], error) {
	s := a.server
	name := request.Msg.Name
	err := s.identity.RevokeToken(ctx, name)
	if errors.Is(err, identity.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no active token is named %q", name))
	}
	if err != nil {
		return nil, apiError(err)
	}
	caller, _ := principalFromContext(ctx)
	fmt.Fprintf(s.log, "jidoka: %s revoked token %q from the web app\n", caller.Name, name)
	s.auditAPI(ctx, request, "token.revoked", name)
	tokens, _, err := s.tokenMessages(ctx, name)
	if err != nil {
		return nil, apiError(err)
	}
	reply := connect.NewResponse(&jidokav1.RevokeTokenResponse{Tokens: tokens})
	if caller.Kind == "token" && caller.Name == name {
		// The token that signed this browser in is gone, so its sign-in ends here.
		// A person's GitHub session is never touched.
		reply.Header().Add("Set-Cookie", s.sessionCookie(callRequest(ctx, request), "", -time.Second).String())
	}
	return reply, nil
}
