package controlplane

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// requestFrom says who sent r. peer is the address that connected. client is
// the person's address: peer, unless peer is one of proxies. Then it is the
// address hops entries from the right of X-Forwarded-For, which the first of
// hops proxies saw. A header with fewer entries skipped a proxy, so only the
// entry peer added counts. At an entry that is not an address, client is the
// last proxy's, never anything further left, which the person could have
// written.
func requestFrom(r *http.Request, proxies config.Proxies, hops int) (client, peer netip.Addr) {
	peer = parseHop(r.RemoteAddr)
	if !proxies.Contains(peer) {
		return peer, peer
	}
	var entries []string
	for _, line := range r.Header.Values("X-Forwarded-For") {
		entries = append(entries, strings.Split(line, ",")...)
	}
	if len(entries) < hops {
		hops = 1
	}
	client = peer
	for i := len(entries) - 1; i >= 0 && i >= len(entries)-hops; i-- {
		hop := parseHop(entries[i])
		if !hop.IsValid() {
			break
		}
		client = hop
	}
	return client, peer
}

// parseHop reads one address from X-Forwarded-For or RemoteAddr, with or
// without a port and brackets. It returns the zero Addr for anything else.
func parseHop(entry string) netip.Addr {
	entry = strings.TrimSpace(entry)
	if addrPort, err := netip.ParseAddrPort(entry); err == nil {
		return addrPort.Addr().Unmap().WithZone("")
	}
	entry = strings.TrimSuffix(strings.TrimPrefix(entry, "["), "]")
	if addr, err := netip.ParseAddr(entry); err == nil {
		return addr.Unmap().WithZone("")
	}
	return netip.Addr{}
}

// origin is requestFrom with the server's proxies, as text, "" for an address
// it could not read. The first X-Forwarded-For from a sender that is not a
// proxy is logged with the sender, since a proxy that is missing from
// server.trusted_proxies makes every person look like the proxy.
func (s *Server) origin(r *http.Request) (client, peer string) {
	server := s.state().config.Server
	clientAddr, peerAddr := requestFrom(r, server.TrustedProxies, server.TrustedProxyHops)
	if len(r.Header.Values("X-Forwarded-For")) > 0 && !server.TrustedProxies.Contains(peerAddr) {
		s.untrustedForward.Do(func() {
			fmt.Fprintf(s.log, "jidoka: ignored X-Forwarded-For from %s, which is not in server.trusted_proxies, so its requests count as its own. Add it if it is your proxy. (Said once.)\n", cmp.Or(addrText(peerAddr), r.RemoteAddr))
		})
	}
	return addrText(clientAddr), addrText(peerAddr)
}

// clientIP is the address of the person who sent r, "" when it is unknown.
func (s *Server) clientIP(r *http.Request) string {
	client, _ := s.origin(r)
	return client
}

func addrText(addr netip.Addr) string {
	if !addr.IsValid() {
		return ""
	}
	return addr.String()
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
	allowed, err := s.identity.AllowSignIn(ctx, s.clientIP(r))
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
