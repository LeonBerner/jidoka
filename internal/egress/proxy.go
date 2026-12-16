// Package egress is the proxy a run's steps reach HTTPS hosts through. A step
// holds a placeholder for each of its credentials, and the proxy puts the
// value in a request only when the request goes to a host the credential is
// bound to.
package egress

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// Options configure a Proxy.
type Options struct {
	// Log is where the proxy says what it refused. Nil discards it.
	Log io.Writer
	// PublicOnly refuses a host that resolves to an internal address, unless
	// the operator named it: in Allowed, or as a credential's host. A proxy on
	// the host must not be a container's way to what the host reaches.
	PublicOnly bool
	// Allowed, when set, are the only hosts runs reach besides their
	// credentials' hosts: host names, or *.name for any name below one.
	Allowed []string
}

// Proxy serves every run of one runner. It reads only the requests to hosts
// a credential of the run is bound to, with certificates from an authority
// of its own, and tunnels every other connection unread.
type Proxy struct {
	options   Options
	authority *authority
	upstream  *http.Transport
	// through is the proxy the runner itself needs to reach a host, if any.
	through func(*http.Request) (*url.URL, error)
	outer   *http.Server
	// inner serves the requests of the connections the proxy reads.
	inner *http.Server
	read  *queue

	// shared, when set, is the run of every request: see NewShared.
	shared *Run

	mu   sync.Mutex
	runs map[string]*Run
}

// New makes a proxy with an authority of its own.
func New(options Options) (*Proxy, error) {
	if options.Log == nil {
		options.Log = io.Discard
	}
	made, err := newAuthority()
	if err != nil {
		return nil, fmt.Errorf("make the egress proxy's certificate: %w", err)
	}
	roots, err := trustedRoots()
	if err != nil {
		return nil, err
	}
	proxy := &Proxy{options: options, authority: made, through: http.ProxyFromEnvironment, read: newQueue(), runs: map[string]*Run{}}
	proxy.upstream = &http.Transport{
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			// Only a credential's host is reached this way, and the operator
			// or the control plane named it. A shared proxy reaches only
			// public hosts all the same.
			return proxy.dial(ctx, address, proxy.shared != nil)
		},
		TLSClientConfig:     &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: dialTimeout,
		IdleConnTimeout:     90 * time.Second,
		MaxIdleConnsPerHost: 16,
		// A compressed answer could hide a value from hider.
		DisableCompression: true,
	}
	quiet := log.New(io.Discard, "", 0)
	proxy.outer = &http.Server{Handler: proxy, ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 5 * time.Minute, ErrorLog: quiet}
	proxy.inner = &http.Server{
		Handler:           http.HandlerFunc(proxy.serveRead),
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       5 * time.Minute,
		ErrorLog:          quiet,
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, readKey{}, conn.(*tls.Conn).NetConn().(*readConn))
		},
	}
	return proxy, nil
}

// Serve answers the connections listener accepts until Close.
func (p *Proxy) Serve(listener net.Listener) {
	go func() { _ = p.inner.Serve(p.read) }()
	go func() { _ = p.outer.Serve(listener) }()
}

// Close stops the proxy and ends every connection through it.
func (p *Proxy) Close() {
	p.mu.Lock()
	runs := make([]*Run, 0, len(p.runs))
	for _, run := range p.runs {
		runs = append(runs, run)
	}
	p.mu.Unlock()
	for _, run := range runs {
		run.Close()
	}
	_ = p.outer.Close()
	_ = p.inner.Close()
	_ = p.read.Close()
	p.upstream.CloseIdleConnections()
}

// Run is one run's use of the proxy.
type Run struct {
	proxy       *Proxy
	password    string
	credentials []Credential
	ctx         context.Context
	end         context.CancelFunc
}

// Open gives a run a password of its own for the proxy, which picks its
// credentials. No other run or process can use them.
func (p *Proxy) Open(credentials []Credential) *Run {
	run := &Run{proxy: p, password: randomHex(), credentials: credentials}
	run.ctx, run.end = context.WithCancel(context.Background())
	p.mu.Lock()
	defer p.mu.Unlock()
	p.runs[run.password] = run
	return run
}

// Close ends the run's use of the proxy and every connection it has open.
func (r *Run) Close() {
	r.proxy.mu.Lock()
	delete(r.proxy.runs, r.password)
	r.proxy.mu.Unlock()
	r.end()
}

// Access is how the run's steps use the proxy, which they reach at address.
func (r *Run) Access(address string) Access {
	return Access{
		Proxy:     (&url.URL{Scheme: "http", User: url.UserPassword("run", r.password), Host: address}).String(),
		Authority: string(r.proxy.authority.pem()),
	}
}

// boundTo are the run's credentials that may go to host and port.
func (r *Run) boundTo(host, port string) []Credential {
	var bound []Credential
	for _, credential := range r.credentials {
		if credential.boundTo(host, port) {
			bound = append(bound, credential)
		}
	}
	return bound
}

// authenticate finds the run whose password the request carries.
func (p *Proxy) authenticate(r *http.Request) *Run {
	scheme, encoded, _ := strings.Cut(r.Header.Get("Proxy-Authorization"), " ")
	pair, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil || !strings.EqualFold(scheme, "Basic") {
		return nil
	}
	_, password, _ := strings.Cut(string(pair), ":")
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.runs[password]
}

// ServeHTTP answers a CONNECT for an HTTPS host, and a request for an http://
// address.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var run *Run
	if p.shared != nil {
		if run = p.admitShared(w, r); run == nil {
			return
		}
	} else if run = p.authenticate(r); run == nil {
		// git sends the password only once it is asked for it.
		w.Header().Set("Proxy-Authenticate", `Basic realm="jidoka"`)
		http.Error(w, "this proxy serves only the runs of its runner", http.StatusProxyAuthRequired)
		return
	}
	if r.Method != http.MethodConnect {
		if r.URL.Scheme != "http" || r.URL.Host == "" {
			http.Error(w, "this is a proxy, not a web server", http.StatusBadRequest)
			return
		}
		host, port := hostPort(r.URL.Host, "80")
		p.forward(w, r, run, "http", host, port)
		return
	}
	host, port := hostPort(r.Host, "443")
	if len(run.boundTo(host, port)) == 0 {
		address := net.JoinHostPort(host, port)
		public, err := p.permit(host)
		if err != nil {
			p.refused(w, address, err)
			return
		}
		upstream, err := p.dial(r.Context(), address, public)
		if err != nil {
			refuseDial(w, err)
			return
		}
		ctx, end := p.tunnelContext(run)
		defer end()
		splice(ctx, w, upstream)
		return
	}
	client, buffered, err := accept(w)
	if err != nil {
		return
	}
	conn := &readConn{Conn: client, reader: buffered, run: run, host: host, port: port}
	conn.forget = context.AfterFunc(run.ctx, func() { _ = client.Close() })
	p.read.add(tls.Server(conn, &tls.Config{
		MinVersion:     tls.VersionTLS12,
		NextProtos:     []string{"h2", "http/1.1"},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return p.authority.leaf(host) },
	}))
}

// hostPort splits an address, with port as its port when it names none.
func hostPort(address, port string) (string, string) {
	if host, named, err := net.SplitHostPort(address); err == nil {
		return strings.ToLower(host), named
	}
	return strings.ToLower(strings.Trim(address, "[]")), port
}

func (p *Proxy) refused(w http.ResponseWriter, address string, err error) {
	fmt.Fprintf(p.options.Log, "jidoka: warning: the egress proxy refused a step's request to %q: %v\n", address, err)
	http.Error(w, err.Error(), http.StatusForbidden)
}

// permit says whether a run may reach a host no credential is bound to, and
// whether the host must then be public.
func (p *Proxy) permit(host string) (public bool, err error) {
	named := slices.ContainsFunc(p.options.Allowed, func(allowed string) bool {
		if below, ok := strings.CutPrefix(allowed, "*"); ok {
			return strings.HasSuffix(host, below)
		}
		return host == allowed
	})
	if len(p.options.Allowed) > 0 && !named {
		return false, errors.New("allowed_hosts does not name this host")
	}
	return p.options.PublicOnly && (!named || p.shared != nil), nil
}

// dial connects to address, through the runner's own proxy when it needs one.
func (p *Proxy) dial(ctx context.Context, address string, public bool) (net.Conn, error) {
	through, err := p.through(&http.Request{URL: &url.URL{Scheme: "https", Host: address}})
	if err != nil {
		return nil, err
	}
	if through != nil {
		// That proxy looks names up itself, so only an address can be checked.
		host, _ := hostPort(address, "")
		if ip, err := netip.ParseAddr(host); err == nil && public && !PublicAddress(ip) {
			return nil, errInternal
		}
		return dialThrough(ctx, through, address)
	}
	if public {
		return dialPublic(ctx, address)
	}
	return (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, "tcp", address)
}

// serveRead answers a request on a connection the proxy reads.
func (p *Proxy) serveRead(w http.ResponseWriter, r *http.Request) {
	conn := r.Context().Value(readKey{}).(*readConn)
	// A front that serves many names routes by this header, so another name
	// in it could take the value to another host.
	if host, port := hostPort(r.Host, conn.port); host != conn.host || port != conn.port {
		p.refused(w, conn.host, errors.New("this request names another host in its Host header"))
		return
	}
	p.forward(w, r, conn.run, "https", conn.host, conn.port)
}

// forward sends a request on with the run's credentials for its host filled
// in, and the answer back with them hidden.
func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, run *Run, scheme, host, port string) {
	address := net.JoinHostPort(host, port)
	if run.ctx.Err() != nil {
		p.refused(w, address, errors.New("the run is over"))
		return
	}
	bound := run.boundTo(host, port)
	transport := http.RoundTripper(p.upstream)
	if len(bound) == 0 {
		public, err := p.permit(host)
		if err != nil {
			p.refused(w, address, err)
			return
		}
		unread := &http.Transport{DisableCompression: true, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			return p.dial(ctx, address, public)
		}}
		transport = unread
	}
	secrets, err := resolve(bound)
	if err != nil {
		fmt.Fprintf(p.options.Log, "jidoka: warning: the egress proxy could not send a step's request to %s: %v\n", address, err)
		http.Error(w, "the runner could not read a credential for this host", http.StatusBadGateway)
		return
	}
	header, target := r.Header.Clone(), *r.URL
	if err := fill(header, &target, secrets); err != nil {
		p.refused(w, address, err)
		return
	}
	(&httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
		Rewrite: func(request *httputil.ProxyRequest) {
			upgrade, connection := request.Out.Header.Get("Upgrade"), request.Out.Header.Get("Connection")
			request.Out.Header = header.Clone()
			for _, name := range hopHeaders(header) {
				request.Out.Header.Del(name)
			}
			if upgrade != "" {
				request.Out.Header.Set("Upgrade", upgrade)
				request.Out.Header.Set("Connection", connection)
			}
			if len(secrets) > 0 {
				request.Out.Header.Del("Accept-Encoding")
			}
			target.Scheme, target.Host = scheme, address
			request.Out.URL, request.Out.Host = &target, r.Host
		},
		ModifyResponse: func(response *http.Response) error {
			// After an upgrade the connection is no longer HTTP.
			if len(secrets) == 0 || response.StatusCode == http.StatusSwitchingProtocols {
				return nil
			}
			for _, values := range response.Header {
				for index := range values {
					values[index] = hide(values[index], secrets)
				}
			}
			if r.Method != http.MethodHead && response.ContentLength != 0 {
				response.Body = newHider(response.Body, secrets)
				response.ContentLength = -1
				response.Header.Del("Content-Length")
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, errInternal) {
				http.Error(w, err.Error(), http.StatusForbidden)
				return
			}
			http.Error(w, hide(fmt.Sprintf("could not reach %s: %v", address, err), secrets), http.StatusBadGateway)
		},
	}).ServeHTTP(w, r)
}

// hopHeaders are the headers of one connection, which a proxy does not pass
// on.
func hopHeaders(header http.Header) []string {
	names := []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Transfer-Encoding", "Upgrade"}
	for _, value := range header.Values("Connection") {
		for name := range strings.SplitSeq(value, ",") {
			names = append(names, strings.TrimSpace(name))
		}
	}
	return names
}

type readKey struct{}

// readConn is a connection to a host that one of run's credentials is bound
// to, which the proxy reads.
type readConn struct {
	net.Conn
	reader     *bufio.Reader
	run        *Run
	host, port string
	forget     func() bool
}

func (c *readConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

func (c *readConn) Close() error {
	c.forget()
	return c.Conn.Close()
}

// queue is a listener that accepts the connections add gives it.
type queue struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newQueue() *queue { return &queue{conns: make(chan net.Conn), closed: make(chan struct{})} }

func (q *queue) add(conn net.Conn) {
	select {
	case q.conns <- conn:
	case <-q.closed:
		_ = conn.Close()
	}
}

func (q *queue) Accept() (net.Conn, error) {
	select {
	case conn := <-q.conns:
		return conn, nil
	case <-q.closed:
		return nil, net.ErrClosed
	}
}

func (q *queue) Close() error {
	q.once.Do(func() { close(q.closed) })
	return nil
}

func (q *queue) Addr() net.Addr { return &net.TCPAddr{} }
