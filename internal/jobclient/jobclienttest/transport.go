// Package jobclienttest has a server for tests of a client on the fake clock of testing/synctest.
package jobclienttest

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

type listener struct {
	connections chan net.Conn
	closed      chan struct{}
	once        sync.Once
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case connection := <-l.connections:
		return connection, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *listener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *listener) Addr() net.Addr { return &net.UnixAddr{Name: "test", Net: "pipe"} }

func (l *listener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.connections <- server:
		return client, nil
	case <-l.closed:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Serve starts an HTTP server and gives the transport that reaches it at each address. The
// connections are pipes in memory, because a socket stops the fake clock. The end of the test waits
// for each call that the server still answers.
func Serve(t *testing.T, handler http.Handler) *http.Transport {
	t.Helper()
	pipes := &listener{connections: make(chan net.Conn), closed: make(chan struct{})}
	var handlers sync.WaitGroup
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlers.Add(1)
		defer handlers.Done()
		handler.ServeHTTP(w, r)
	})}
	served := make(chan struct{})
	go func() {
		defer close(served)
		_ = server.Serve(pipes)
	}()
	transport := &http.Transport{DialContext: pipes.dial}
	t.Cleanup(func() {
		transport.CloseIdleConnections()
		_ = server.Close()
		<-served
		handlers.Wait()
	})
	return transport
}

// Network is a TLS server behind a relay in memory.
type Network struct {
	server *listener
	roots  *x509.CertPool

	mu     sync.Mutex
	relays []*relay
	copies sync.WaitGroup
}

// ServeTLS serves https://example.com, the name in the certificate of httptest.
func ServeTLS(t *testing.T, withHTTP2 bool, handler http.Handler) *Network {
	t.Helper()
	network := &Network{server: &listener{connections: make(chan net.Conn), closed: make(chan struct{})}, roots: x509.NewCertPool()}
	server := &httptest.Server{Listener: network.server, Config: &http.Server{Handler: handler}, EnableHTTP2: withHTTP2}
	server.StartTLS()
	network.roots.AddCert(server.Certificate())
	t.Cleanup(func() {
		server.CloseClientConnections()
		server.Close()
		network.close()
	})
	return network
}

// Reach gives a copy of the transport that reaches the server through the relay.
func (n *Network) Reach(transport *http.Transport) *http.Transport {
	reaches := transport.Clone()
	reaches.Proxy = nil
	reaches.DialContext = n.dial
	reaches.TLSClientConfig = &tls.Config{RootCAs: n.roots}
	return reaches
}

func (n *Network) dial(ctx context.Context, network, address string) (net.Conn, error) {
	outside, inside := net.Pipe()
	server, err := n.server.dial(ctx, network, address)
	if err != nil {
		return nil, err
	}
	between := &relay{client: inside, server: server}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.relays = append(n.relays, between)
	n.copies.Go(func() { between.copy(server, inside) })
	n.copies.Go(func() { between.copy(inside, server) })
	return outside, nil
}

// Drop loses all that the connections of now still send, and neither side sees an end.
func (n *Network) Drop() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, between := range n.relays {
		between.drop()
	}
}

func (n *Network) close() {
	n.mu.Lock()
	for _, between := range n.relays {
		_, _ = between.client.Close(), between.server.Close()
	}
	n.mu.Unlock()
	n.copies.Wait()
}

type relay struct {
	client, server net.Conn

	mu      sync.Mutex
	dropped bool
}

func (r *relay) drop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dropped = true
}

func (r *relay) drops() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dropped
}

func (r *relay) copy(to, from net.Conn) {
	part := make([]byte, 32<<10)
	for {
		n, err := from.Read(part)
		if r.drops() {
			if err != nil {
				return
			}
			continue
		}
		if err == nil {
			_, err = to.Write(part[:n])
		}
		if err != nil {
			_ = to.Close()
			return
		}
	}
}
