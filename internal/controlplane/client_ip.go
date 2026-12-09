package controlplane

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/identity"
)

// clientIP extracts the caller IP respecting server.trusted_proxy_hops.
// With trustedProxyHops == 0 (the default), X-Forwarded-For is ignored so a
// direct VM cannot be spoofed. With N > 0 trusted hops, it combines all
// X-Forwarded-For header values in order (RFC 9110 §5.3) and selects the IP
// N hops from the right, falling back to r.RemoteAddr.
func clientIP(r *http.Request, trustedProxyHops int) string {
	if r == nil {
		return ""
	}
	if trustedProxyHops > 0 {
		if xffValues := r.Header.Values("X-Forwarded-For"); len(xffValues) > 0 {
			ips := make([]string, 0, len(xffValues))
			for _, value := range xffValues {
				for _, part := range strings.Split(value, ",") {
					candidate := strings.TrimSpace(part)
					if ip := net.ParseIP(candidate); ip != nil {
						ips = append(ips, ip.String())
					}
				}
			}
			if len(ips) >= trustedProxyHops {
				return ips[len(ips)-trustedProxyHops]
			}
			if len(ips) > 0 {
				return ips[0]
			}
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return host
}

// retryAfter is the Retry-After of a refused attempt to sign in: by then the
// client has earned back an attempt.
var retryAfter = strconv.Itoa(int(identity.SignInInterval.Seconds()))

// errTooManyAttempts refuses an attempt to sign in over the limit of its address.
var errTooManyAttempts = errors.New("too many attempts; try again shortly")

// allowSignIn counts an attempt to sign in from the caller of r and returns
// errTooManyAttempts when the caller's address has made too many. Identity
// counts in the database, so the limit holds across every process.
func (s *Server) allowSignIn(ctx context.Context, r *http.Request) error {
	allowed, err := s.identity.AllowSignIn(ctx, clientIP(r, s.state().config.Server.TrustedProxyHops))
	if err != nil {
		return err
	}
	if !allowed {
		return errTooManyAttempts
	}
	return nil
}

// writeSignInRefusal writes the response to a request that allowSignIn refused.
func (s *Server) writeSignInRefusal(w http.ResponseWriter, r *http.Request, err error) {
	if !errors.Is(err, errTooManyAttempts) {
		writeError(w, http.StatusInternalServerError, s.internal(r.URL.Path, err))
		return
	}
	w.Header().Set("Retry-After", retryAfter)
	writeError(w, http.StatusTooManyRequests, err)
}
