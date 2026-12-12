package controlplane

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// requestFrom says who sent r. peer is the address that connected. client is
// the person's address: peer, unless peer is one of proxies. Then client is
// read from X-Forwarded-For, right to left. An entry that is one of proxies is
// passed over, since that proxy wrote the entry to its left, and the first
// entry that is not is the client. Nothing further left is read, since the
// person could have written it. At an entry that is not an address the walk
// stops, and the client is the last proxy it passed. If every entry is a
// proxy, the client is the leftmost. The header is read in place, and only as
// far as the client.
func requestFrom(r *http.Request, proxies config.Proxies) (client, peer netip.Addr) {
	peer = parseHop(r.RemoteAddr)
	client = peer
	if !proxies.Contains(peer) {
		return client, peer
	}
	lines := r.Header.Values("X-Forwarded-For")
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		for {
			comma := strings.LastIndexByte(line, ',')
			hop := parseHop(line[comma+1:])
			if !hop.IsValid() {
				return client, peer
			}
			client = hop
			if !proxies.Contains(hop) {
				return client, peer
			}
			if comma < 0 {
				break
			}
			line = line[:comma]
		}
	}
	return client, peer
}

// parseHop reads one address from X-Forwarded-For or RemoteAddr, with or
// without a port and brackets. It returns the zero Addr for anything else. It
// tries one parse, so an address costs no allocation.
func parseHop(entry string) netip.Addr {
	entry = strings.TrimSpace(entry)
	var addr netip.Addr
	var err error
	switch {
	case strings.HasPrefix(entry, "[") && strings.HasSuffix(entry, "]"):
		addr, err = netip.ParseAddr(entry[1 : len(entry)-1])
	case strings.HasPrefix(entry, "[") || strings.Count(entry, ":") == 1:
		var addrPort netip.AddrPort
		addrPort, err = netip.ParseAddrPort(entry)
		addr = addrPort.Addr()
	default:
		addr, err = netip.ParseAddr(entry)
	}
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap().WithZone("")
}

// maxIgnoredSenders is how many senders origin names in the log, so that
// requests from ever more addresses cannot fill it.
const maxIgnoredSenders = 8

// ignoredSenders is the senders whose X-Forwarded-For origin has said it
// ignored, the first maxIgnoredSenders of them.
type ignoredSenders struct {
	mu      sync.Mutex
	senders []netip.Addr
}

// add reports whether sender is new and there was room to remember it.
func (s *ignoredSenders) add(sender netip.Addr) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.senders) == maxIgnoredSenders || slices.Contains(s.senders, sender) {
		return false
	}
	s.senders = append(s.senders, sender)
	return true
}

// origin is requestFrom with the server's proxies, as text, "" for an address
// it could not read. X-Forwarded-For from a sender that is not a proxy is
// logged with the sender, once for each of the first maxIgnoredSenders, since
// a proxy that is missing from server.trusted_proxies makes every person look
// like the proxy.
func (s *Server) origin(r *http.Request) (client, peer string) {
	proxies := s.state().config.Server.TrustedProxies
	clientAddr, peerAddr := requestFrom(r, proxies)
	if len(r.Header.Values("X-Forwarded-For")) > 0 && !proxies.Contains(peerAddr) && s.ignoredForward.add(peerAddr) {
		fmt.Fprintf(s.log, "jidoka: ignored X-Forwarded-For from %s, which is not in server.trusted_proxies, so its requests count as its own. Add it only if it is your proxy's address. (Said once for each of the first %d senders.)\n", cmp.Or(addrText(peerAddr), r.RemoteAddr), maxIgnoredSenders)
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

// TrustedProxyWarnings warns at start about each server.trusted_proxies entry
// that more than a proxy may connect from: one that holds an address of this
// machine, which every process here can connect from, or else a range wider
// than one address outside link-local, which no client beyond the link sends
// from. own is the machine's interface addresses, from net.InterfaceAddrs. A
// loopback entry is this machine's whether or not own lists it. A range that
// starts in link-local lies inside it, since config refuses a wider one.
// gateways is the machine's default gateways, from DefaultGateways: behind a
// port Docker publishes, every process on the host, and a step that reaches
// the host, connects from the gateway.
func TrustedProxyWarnings(proxies config.Proxies, own []net.Addr, gateways []netip.Addr) []string {
	var warnings []string
	for _, proxy := range proxies {
		if gateway, ok := gatewayIn(proxy, gateways); ok {
			warnings = append(warnings, fmt.Sprintf("server.trusted_proxies trusts %s, this machine's gateway: behind a published port every process on the host connects from it, agent steps included when they can reach the host, and can name any address in X-Forwarded-For; put the proxy on a network of its own and trust its address instead", gateway))
			continue
		}
		if addr, ok := ownAddressIn(proxy, own); ok {
			trusted := addr.String()
			if !proxy.IsSingleIP() {
				trusted = fmt.Sprintf("%s, which holds %s", proxy, addr)
			}
			warnings = append(warnings, fmt.Sprintf("server.trusted_proxies trusts %s, an address of this machine: every process here, agent steps included, can connect from it and name any address in X-Forwarded-For; trust it only if no code you do not trust runs here", trusted))
			continue
		}
		if !proxy.IsSingleIP() && !proxy.Addr().IsLinkLocalUnicast() {
			warnings = append(warnings, fmt.Sprintf("server.trusted_proxies believes X-Forwarded-For from every address in %s, so only proxies may use those addresses", proxy))
		}
	}
	return warnings
}

// ownAddressIn returns an address of this machine that proxy holds.
func gatewayIn(proxy netip.Prefix, gateways []netip.Addr) (netip.Addr, bool) {
	for _, gateway := range gateways {
		if proxy.Contains(gateway) {
			return gateway, true
		}
	}
	return netip.Addr{}, false
}

// DefaultGateways reads the IPv4 default gateways from the text of Linux's
// /proc/net/route. Anything it cannot read gives no gateway.
func DefaultGateways(routes string) []netip.Addr {
	var gateways []netip.Addr
	for _, line := range strings.Split(routes, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != "00000000" {
			continue
		}
		raw, err := strconv.ParseUint(fields[2], 16, 32)
		if err != nil || raw == 0 {
			continue
		}
		// The kernel writes the address in host byte order, little-endian here.
		gateways = append(gateways, netip.AddrFrom4([4]byte{byte(raw), byte(raw >> 8), byte(raw >> 16), byte(raw >> 24)}))
	}
	return gateways
}

func ownAddressIn(proxy netip.Prefix, own []net.Addr) (netip.Addr, bool) {
	for _, addr := range own {
		ipNet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		if ip, ok := netip.AddrFromSlice(ipNet.IP); ok && proxy.Contains(ip.Unmap()) {
			return ip.Unmap(), true
		}
	}
	return proxy.Addr(), proxy.Addr().IsLoopback()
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
