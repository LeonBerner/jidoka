package controlplane

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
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

// If peer is one of proxies, requestFrom reads X-Forwarded-For from right to
// left and passes over each entry that a proxy wrote. The first entry that is not
// a proxy is the client. It reads nothing further left, since the person can write
// that part.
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

// Requests from always more addresses cannot fill the log.
const maxIgnoredSenders = 8

type ignoredSenders struct {
	mu      sync.Mutex
	senders []netip.Addr
}

func (s *ignoredSenders) add(sender netip.Addr) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.senders) == maxIgnoredSenders || slices.Contains(s.senders, sender) {
		return false
	}
	s.senders = append(s.senders, sender)
	return true
}

type origins struct {
	current *current
	ignored ignoredSenders
	log     io.Writer
}

func (o *origins) of(r *http.Request) (client, peer netip.Addr) {
	proxies := o.current.state.Load().config.Server.TrustedProxies
	client, peer = requestFrom(r, proxies)
	if len(r.Header.Values("X-Forwarded-For")) > 0 && !proxies.Contains(peer) && o.ignored.add(peer) {
		fmt.Fprintf(o.log, "jidoka: ignored X-Forwarded-For from %s, which is not in server.trusted_proxies, so its requests count as its own. Add it only if it is your proxy's address. (Said once for each of the first %d senders.)\n", cmp.Or(addrText(peer), r.RemoteAddr), maxIgnoredSenders)
	}
	return client, peer
}

func (o *origins) text(r *http.Request) (client, peer string) {
	from, sender := o.of(r)
	return addrText(from), addrText(sender)
}

func (a authenticator) clientIP(r *http.Request) string {
	client, _ := a.origins.text(r)
	return client
}

func addrText(addr netip.Addr) string {
	if !addr.IsValid() {
		return ""
	}
	return addr.String()
}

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
		if !proxy.IsSingleIP() {
			warnings = append(warnings, fmt.Sprintf("server.trusted_proxies believes X-Forwarded-For from every address in %s, so only proxies may use those addresses", proxy))
		}
	}
	return warnings
}

func gatewayIn(proxy netip.Prefix, gateways []netip.Addr) (netip.Addr, bool) {
	for _, gateway := range gateways {
		if proxy.Contains(gateway) {
			return gateway, true
		}
	}
	return netip.Addr{}, false
}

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

var retryAfter = strconv.Itoa(int(identity.SignInInterval.Seconds()))

var errTooManyAttempts = errors.New("too many attempts; try again shortly")

func (a authenticator) allowSignIn(ctx context.Context, r *http.Request) error {
	client, _ := a.origins.of(r)
	allowed, err := a.identity.AllowSignIn(ctx, config.Unmap(client))
	if err != nil {
		return err
	}
	if !allowed {
		return errTooManyAttempts
	}
	return nil
}

func (s *Server) writeSignInRefusal(w http.ResponseWriter, r *http.Request, err error) {
	if !errors.Is(err, errTooManyAttempts) {
		writeError(w, http.StatusInternalServerError, s.internal(r.URL.Path, err))
		return
	}
	w.Header().Set("Retry-After", retryAfter)
	writeError(w, http.StatusTooManyRequests, err)
}
