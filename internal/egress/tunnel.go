package egress

import (
	"bufio"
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

// dialTimeout bounds how long the proxy takes to reach a host.
const dialTimeout = 10 * time.Second

var (
	errInternal    = errors.New("internal destination denied")
	errUnavailable = errors.New("destination unavailable")
)

var reservedNetworks = func() []netip.Prefix {
	var networks []netip.Prefix
	for _, cidr := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32"} {
		networks = append(networks, netip.MustParsePrefix(cidr))
	}
	return networks
}()

// PublicAddress excludes internal, metadata, multicast and reserved networks.
func PublicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	return !slices.ContainsFunc(reservedNetworks, func(network netip.Prefix) bool { return network.Contains(ip) })
}

// refuseDial answers a CONNECT whose destination could not be dialled.
func refuseDial(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	if errors.Is(err, errInternal) {
		status = http.StatusForbidden
	}
	http.Error(w, err.Error(), status)
}

// splice answers a CONNECT and copies bytes both ways until either side
// closes or ctx ends. It closes upstream.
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

// accept takes over a CONNECT's connection and tells the client it is open.
// The client's bytes are read from the returned reader, which holds any it
// sent early.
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

// dialPublic connects to address, whose host must resolve only to public
// addresses. It connects to one it checked, so a second lookup cannot answer
// with another.
func dialPublic(ctx context.Context, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, errUnavailable
	}
	if slices.ContainsFunc(ips, func(ip netip.Addr) bool { return !PublicAddress(ip) }) {
		return nil, errInternal
	}
	for _, ip := range ips {
		upstream, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), port))
		if err == nil {
			return upstream, nil
		}
	}
	return nil, errUnavailable
}

// dialThrough connects to address through another HTTP proxy.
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

// earlyConn is a connection some of whose bytes are already in reader.
type earlyConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *earlyConn) Read(p []byte) (int, error) { return c.reader.Read(p) }
