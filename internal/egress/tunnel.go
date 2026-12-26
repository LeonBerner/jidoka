package egress

import (
	"bufio"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"time"
)

const (
	dialTimeout = 10 * time.Second
	nextAddress = 250 * time.Millisecond
)

var (
	errInternal    = errors.New("internal destination denied")
	errUnavailable = errors.New("destination unavailable")
)

var reservedNetworks = func() []netip.Prefix {
	var networks []netip.Prefix
	for _, cidr := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32", "::/96", "64:ff9b:1::/48", "fec0::/10"} {
		networks = append(networks, netip.MustParsePrefix(cidr))
	}
	return networks
}()

var translated, sixToFour = netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("2002::/16")

// A gateway sends these forms of an IPv6 address on to the IPv4 address in them.
func heldIPv4(ip netip.Addr) netip.Addr {
	bytes := ip.As16()
	switch {
	case translated.Contains(ip):
		return netip.AddrFrom4([4]byte(bytes[12:16]))
	case sixToFour.Contains(ip):
		return netip.AddrFrom4([4]byte(bytes[2:6]))
	}
	return ip
}

func PublicAddress(ip netip.Addr) bool {
	ip = heldIPv4(ip.Unmap().WithZone(""))
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	return !slices.ContainsFunc(reservedNetworks, func(network netip.Prefix) bool { return network.Contains(ip) })
}

func refuseDial(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	if errors.Is(err, errInternal) {
		status = http.StatusForbidden
	}
	http.Error(w, err.Error(), status)
}

func splice(ctx context.Context, w http.ResponseWriter, upstream net.Conn) {
	defer upstream.Close()
	client, buffered, err := accept(w)
	if err != nil {
		return
	}
	defer client.Close()
	defer context.AfterFunc(ctx, func() { _ = client.Close(); _ = upstream.Close() })()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(upstream, buffered)
		if half, ok := upstream.(interface{ CloseWrite() error }); ok {
			_ = half.CloseWrite()
		}
	}()
	_, _ = io.Copy(client, upstream)
	_ = client.Close()
	_ = upstream.Close()
	<-done
}

func accept(w http.ResponseWriter) (net.Conn, *bufio.Reader, error) {
	client, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, "tunnel unavailable", http.StatusInternalServerError)
		return nil, nil, err
	}
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		_ = client.Close()
		return nil, nil, err
	}
	return client, buffered.Reader, nil
}

// dialChecked connects to the addresses it checked, so a second lookup cannot
// give another.
func (p *Proxy) dialChecked(ctx context.Context, through *url.URL, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	if through != nil {
		// That proxy looks names up itself, so only an address can be checked.
		var shown []netip.Addr
		if ip, err := netip.ParseAddr(host); err == nil {
			shown = append(shown, ip)
		} else if ip, ok := shownAddress(host); ok && p.reach != nil {
			shown = append(shown, ip)
		}
		if err := p.check(ctx, host, port, shown); err != nil {
			return nil, err
		}
		return dialThrough(ctx, through, address)
	}
	ips, err := p.lookup(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, p.unavailable(err)
	}
	if err := p.check(ctx, host, port, ips); err != nil {
		return nil, err
	}
	return p.connectFirst(ctx, ips, port)
}

// A container must not learn about the network of its runner.
func (p *Proxy) unavailable(cause error) error {
	if p.reach == nil || cause == nil {
		return errUnavailable
	}
	return fmt.Errorf("%w: %w", errUnavailable, cause)
}

// An address that never answers must not use up the time of the next ones.
func (p *Proxy) connectFirst(ctx context.Context, ips []netip.Addr, port string) (net.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		conn net.Conn
		err  error
	}
	answers := make(chan answer, len(ips))
	var first error
	for waiting := 0; len(ips) > 0 || waiting > 0; {
		var next <-chan time.Time
		if len(ips) > 0 {
			address := net.JoinHostPort(ips[0].String(), port)
			ips, waiting = ips[1:], waiting+1
			go func() {
				conn, err := p.connect(ctx, "tcp", address)
				answers <- answer{conn, err}
			}()
			next = time.After(nextAddress)
		}
		select {
		case got := <-answers:
			waiting--
			if got.err != nil {
				first = cmp.Or(first, got.err)
				continue
			}
			go func() {
				for range waiting {
					if late := <-answers; late.err == nil {
						_ = late.conn.Close()
					}
				}
			}()
			return got.conn, nil
		case <-next:
		}
	}
	return nil, p.unavailable(first)
}

func dialThrough(ctx context.Context, proxy *url.URL, address string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	port := proxy.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[proxy.Scheme]
	}
	var dialer interface {
		DialContext(ctx context.Context, network, address string) (net.Conn, error)
	} = &net.Dialer{}
	switch proxy.Scheme {
	case "http":
	case "https":
		dialer = newTLSDialer(proxy.Hostname())
	default:
		return nil, fmt.Errorf("the runner's own proxy is %s://, and only http:// and https:// work", proxy.Scheme)
	}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(proxy.Hostname(), port))
	if err != nil {
		return nil, err
	}
	defer context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })()
	request := "CONNECT " + address + " HTTP/1.1\r\nHost: " + address + "\r\n"
	if proxy.User != nil {
		password, _ := proxy.User.Password()
		request += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(proxy.User.Username()+":"+password)) + "\r\n"
	}
	if _, err := io.WriteString(conn, request+"\r\n"); err != nil {
		_ = conn.Close()
		return nil, err
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("the runner's own proxy answered %s", response.Status)
	}
	return &earlyConn{Conn: conn, reader: reader}, nil
}

type earlyConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *earlyConn) Read(p []byte) (int, error) { return c.reader.Read(p) }
