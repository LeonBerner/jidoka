package egress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const (
	maxLoggedRefusals = 20
	maxShownAddress   = 300
)

var hostName = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?(\.[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?)*\.?$`)

type endpoint struct{ host, port string }

func newEndpoint(host, port string) (endpoint, error) {
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return endpoint{}, fmt.Errorf("%q is not a port", port)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.Unmap().String()
	}
	return endpoint{host: strings.ToLower(host), port: strconv.FormatUint(number, 10)}, nil
}

func (e endpoint) String() string { return net.JoinHostPort(e.host, e.port) }

func parseReach(entry string) (endpoint, error) {
	host, port, err := net.SplitHostPort(strings.ToLower(strings.TrimSpace(entry)))
	if err == nil {
		ip, notAddress := netip.ParseAddr(host)
		if hostName.MatchString(host) || notAddress == nil && ip.Zone() == "" {
			if parsed, err := newEndpoint(host, port); err == nil {
				return parsed, nil
			}
		}
	}
	return endpoint{}, fmt.Errorf("%q must be one host and one port, such as forge.home:3000 or [fd12::7]:8080", entry)
}

// CheckReach looks up no name, so it finds only a control plane that the text shows.
func CheckReach(entries []string, controlPlane string) ([]string, error) {
	made, err := newReach(Options{Reach: entries, ControlPlane: controlPlane})
	if err != nil {
		return nil, err
	}
	var checked []string
	for _, each := range made.open {
		checked = append(checked, each.String())
	}
	return checked, nil
}

type reach struct {
	setting string
	open    []endpoint
	// Its zero value is no control plane.
	controlPlane endpoint
}

func newReach(options Options) (*reach, error) {
	made := &reach{setting: options.ReachSetting}
	if options.ControlPlane != "" {
		host, port, err := net.SplitHostPort(options.ControlPlane)
		if err == nil {
			made.controlPlane, err = newEndpoint(host, port)
		}
		if err != nil {
			return nil, fmt.Errorf("the address of the control plane: %w", err)
		}
	}
	for _, entry := range options.Reach {
		each, err := parseReach(entry)
		if err != nil {
			return nil, err
		}
		if made.showsControlPlane(each) {
			return nil, fmt.Errorf("%q is the address of the control plane, which no step can reach", entry)
		}
		made.open = append(made.open, each)
	}
	return made, nil
}

func (r *reach) showsControlPlane(each endpoint) bool {
	if each.port != r.controlPlane.port {
		return false
	}
	if strings.TrimSuffix(each.host, ".") == strings.TrimSuffix(r.controlPlane.host, ".") {
		return true
	}
	ip, shown := shownAddress(each.host)
	own, known := shownAddress(r.controlPlane.host)
	return shown && known && (ip == own || onLoopback(ip) && onLoopback(own))
}

// Resolvers also take the short, octal and hexadecimal forms of an IPv4 address.
func shownAddress(host string) (netip.Addr, bool) {
	host = strings.TrimSuffix(host, ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Unmap(), true
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return netip.AddrFrom4([4]byte{127, 0, 0, 1}), true
	}
	parts := strings.Split(host, ".")
	if len(parts) > 4 {
		return netip.Addr{}, false
	}
	var address uint64
	for index, part := range parts {
		number, err := strconv.ParseUint(part, 0, 32)
		width := 8
		if index == len(parts)-1 {
			width = 8 * (5 - len(parts))
		}
		if err != nil || number>>width != 0 {
			return netip.Addr{}, false
		}
		address = address<<width | number
	}
	return netip.AddrFrom4([4]byte{byte(address >> 24), byte(address >> 16), byte(address >> 8), byte(address)}), true
}

// A connection to the unspecified address goes to this machine.
func onLoopback(ip netip.Addr) bool { return ip.IsLoopback() || ip.IsUnspecified() }

func ownAddresses() ([]netip.Addr, error) {
	found, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var own []netip.Addr
	for _, each := range found {
		if network, ok := each.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(network.IP); ok {
				own = append(own, ip.Unmap())
			}
		}
	}
	return own, nil
}

// ips is empty for a name that the runner's own proxy looks up.
func (p *Proxy) check(ctx context.Context, host, port string, ips []netip.Addr) error {
	private := slices.ContainsFunc(ips, func(ip netip.Addr) bool { return !PublicAddress(ip) })
	if p.reach == nil {
		if private {
			return errInternal
		}
		return nil
	}
	asked, err := newEndpoint(host, port)
	if err != nil {
		return errUnavailable
	}
	named := slices.Contains(p.reach.open, asked)
	if asked.port == p.reach.controlPlane.port && len(ips) > 0 {
		found, err := p.isControlPlane(ctx, ips, private || named)
		if err != nil {
			return refuse(asked, "because the runner could not find out if it is the control plane")
		}
		if found {
			return refuse(asked, "because it is the control plane")
		}
	}
	if !private || named {
		return nil
	}
	if p.reach.setting == "" {
		return refuse(asked, "because its address is not public")
	}
	return refuse(asked, "because its address is not public. The setting "+p.reach.setting+" can open this host and port")
}

// isControlPlane counts all addresses of this machine as one, because a
// control plane that listens on one can answer on another. Only everywhere makes
// it look up a control plane when no address in ips is of this machine.
func (p *Proxy) isControlPlane(ctx context.Context, ips []netip.Addr, everywhere bool) (bool, error) {
	own, err := p.own()
	if err != nil {
		return false, err
	}
	plain := func(ip netip.Addr) netip.Addr { return heldIPv4(ip.Unmap().WithZone("")) }
	onThisMachine := func(ip netip.Addr) bool {
		return onLoopback(plain(ip)) || slices.ContainsFunc(own, func(each netip.Addr) bool { return plain(each) == plain(ip) })
	}
	askedHere := slices.ContainsFunc(ips, onThisMachine)
	if !everywhere && !askedHere {
		return false, nil
	}
	host := p.reach.controlPlane.host
	planes := []netip.Addr{}
	if ip, shown := shownAddress(host); shown {
		planes = append(planes, ip)
	} else if planes, err = p.lookup(ctx, "ip", host); err != nil {
		return false, err
	}
	return slices.ContainsFunc(planes, func(plane netip.Addr) bool {
		return askedHere && onThisMachine(plane) || slices.ContainsFunc(ips, func(ip netip.Addr) bool { return plain(ip) == plain(plane) })
	}), nil
}

type refusal struct{ reason string }

func refuse(asked endpoint, why string) error {
	address := asked.String()
	if len(address) > maxShownAddress {
		address = address[:maxShownAddress] + "..."
	}
	return &refusal{reason: "a step cannot reach " + strconv.QuoteToASCII(address) + ", " + why}
}

func (r *refusal) Error() string { return r.reason }

func (r *refusal) Is(target error) bool { return target == errInternal }

type refusals struct {
	mu     sync.Mutex
	logged map[string]bool
}

// A step can repeat a request without end, so the log gets each refusal once,
// and only the first ones of a run.
func (r *refusals) log(output io.Writer, err error) {
	var refused *refusal
	if !errors.As(err, &refused) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.logged[refused.reason] || len(r.logged) > maxLoggedRefusals {
		return
	}
	if r.logged == nil {
		r.logged = map[string]bool{}
	}
	r.logged[refused.reason] = true
	if len(r.logged) > maxLoggedRefusals {
		fmt.Fprintln(output, "tsune: warning: the egress proxy refused more requests of the same run, and logs no more of them")
		return
	}
	fmt.Fprintf(output, "tsune: warning: the egress proxy refused a request: %s\n", refused.reason)
}

// Many tools drop the body of a refused CONNECT and show its status line.
func refuseConnect(w http.ResponseWriter, err error) {
	client, _, hijacked := http.NewResponseController(w).Hijack()
	if hijacked != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	defer client.Close()
	fmt.Fprintf(client, "HTTP/1.1 403 Forbidden: %s\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s\n", err, len(err.Error())+1, err)
}
