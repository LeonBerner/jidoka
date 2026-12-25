// Package apicall answers what a handler of the API asks about a call: who makes it, and what that
// caller may see and change. It also has the code of an error and the audit log.
package apicall

import (
	"context"
	"crypto/tls"
	"net/http"

	"connectrpc.com/connect"

	"github.com/LeonBerner/jidoka/internal/identity"
)

type Caller struct {
	UserID     string
	TokenID    string
	Name       string
	AuthMethod string
}

func (c Caller) Maker() identity.Maker {
	return identity.Maker{UserID: c.UserID, TokenID: c.TokenID}
}

func (c Caller) ID() string {
	if c.UserID != "" {
		return c.UserID
	}
	return c.TokenID
}

type (
	callerKey  struct{}
	requestKey struct{}
	viaTLSKey  struct{}
)

func WithCaller(ctx context.Context, caller Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, caller)
}

func CallerFrom(ctx context.Context) (Caller, bool) {
	caller, ok := ctx.Value(callerKey{}).(Caller)
	return caller, ok
}

func WithRequest(ctx context.Context, r *http.Request) context.Context {
	return context.WithValue(ctx, requestKey{}, r)
}

func WithTLS(ctx context.Context, viaTLS bool) context.Context {
	return context.WithValue(ctx, viaTLSKey{}, viaTLS)
}

func HTTPRequest(ctx context.Context, request connect.AnyRequest) *http.Request {
	r := (&http.Request{Method: request.HTTPMethod(), RemoteAddr: request.Peer().Addr, Header: request.Header()}).WithContext(ctx)
	if viaTLS, _ := ctx.Value(viaTLSKey{}).(bool); viaTLS {
		r.TLS = &tls.ConnectionState{}
	}
	return r
}
