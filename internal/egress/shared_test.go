package egress

import (
	"net"
	"net/http"
	"strings"
	"testing"
)

// A run of a cluster works out the placeholder by itself and asks the proxy
// for the certificate, and the proxy fills the key in.
func TestASharedProxyFillsInItsCredentials(t *testing.T) {
	w := newWorld(t, Options{}, nil)
	credential := Credential{Name: "API_KEY", Placeholder: SharedPlaceholder("API_KEY"), Hosts: []string{"api.example.com"}, Value: fixed(realKey)}
	shared, err := NewShared([]string{"registry.example.com"}, []Credential{credential}, w.log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(shared.Close)
	// The test's server stands in for every public host.
	shared.through, shared.upstream.TLSClientConfig = w.proxy.through, w.proxy.upstream.TLSClientConfig
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	shared.Serve(listener)
	access, err := SharedAccess(t.Context(), "http://"+listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	client := clientOf(access)
	if status, body := get(t, client, "https://api.example.com/v1", func(r *http.Request) { r.Header.Set("X-Api-Key", SharedPlaceholder("API_KEY")) }); status != http.StatusOK {
		t.Fatalf("status = %d: %s", status, body)
	}
	if got := (<-w.seen).Header.Get("X-Api-Key"); got != realKey {
		t.Fatalf("the host got %q", got)
	}
	if _, err := client.Get("https://other.example.com/"); err == nil || !strings.Contains(err.Error(), "Forbidden") {
		t.Fatalf("a host that is not allowed: %v", err)
	}
}

// Even an allowed or bound host must be public: a name that points inside the
// cluster would otherwise open it to every run.
func TestASharedProxyReachesOnlyPublicHosts(t *testing.T) {
	credential := Credential{Name: "API_KEY", Placeholder: SharedPlaceholder("API_KEY"), Hosts: []string{"127.0.0.1"}, Value: fixed(realKey)}
	shared, err := NewShared([]string{"127.0.0.2"}, []Credential{credential}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(shared.Close)
	if public, err := shared.permit("127.0.0.2"); err != nil || !public {
		t.Fatalf("an allowed host may be internal: %v, %v", public, err)
	}
	if _, err := shared.upstream.DialContext(t.Context(), "tcp", "127.0.0.1:443"); err != errInternal {
		t.Fatalf("a credential's host may be internal: %v", err)
	}
	if none, err := NewShared(nil, nil, nil); err != nil {
		t.Fatal(err)
	} else if _, err := none.permit("example.com"); err == nil {
		t.Fatal("a proxy with no allowed hosts allows every host")
	}
}
