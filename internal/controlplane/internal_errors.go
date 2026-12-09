package controlplane

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
)

// errInternal is all a caller reads of a failure on the control plane's own
// side, such as in its database. What went wrong goes to the log.
var errInternal = errors.New("internal error")

// internal logs why a call to path failed on the control plane's side and
// returns errInternal to answer it with.
func (s *Server) internal(path string, err error) error {
	fmt.Fprintf(s.log, "jidoka: %s failed: %v\n", path, err)
	return errInternal
}

// hideInternalErrors answers a call whose handler failed with an internal or
// unknown error with errInternal, and logs the error instead. Every other code
// carries a message meant for the caller and passes unchanged. A call whose
// caller has gone reads nothing, so its error is not logged.
func (s *Server) hideInternalErrors() connect.Option {
	hide := func(ctx context.Context, procedure string, err error) error {
		if err == nil || ctx.Err() != nil {
			return err
		}
		code := connect.CodeOf(err)
		if code != connect.CodeInternal && code != connect.CodeUnknown {
			return err
		}
		return connect.NewError(code, s.internal(procedure, err))
	}
	return connect.WithInterceptors(internalErrors{
		unary: func(next connect.UnaryFunc) connect.UnaryFunc {
			return func(ctx context.Context, request connect.AnyRequest) (connect.AnyResponse, error) {
				response, err := next(ctx, request)
				return response, hide(ctx, request.Spec().Procedure, err)
			}
		},
		stream: func(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
			return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
				return hide(ctx, conn.Spec().Procedure, next(ctx, conn))
			}
		},
	})
}

// internalErrors is the interceptor hideInternalErrors makes. It wraps only
// the handler side.
type internalErrors struct {
	unary  func(connect.UnaryFunc) connect.UnaryFunc
	stream func(connect.StreamingHandlerFunc) connect.StreamingHandlerFunc
}

func (i internalErrors) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc { return i.unary(next) }

func (i internalErrors) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (i internalErrors) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return i.stream(next)
}
