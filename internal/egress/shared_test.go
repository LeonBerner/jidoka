package egress

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// sharedWorld is a cluster's proxy in front of the world's server, with its
// registrations served on a listener of their own.
func sharedWorld(t *testing.T, w world, held map[string]func() (string, error)) (shared *Proxy, address, registrations string) {
	t.Helper()
	shared, err := NewShared([]string{"registry.example.com"}, held, w.log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(shared.Close)
	// The test's server stands in for every public host.
	shared.through, shared.upstream.TLSClientConfig = w.proxy.through, w.proxy.upstream.TLSClientConfig
	listen := func() net.Listener {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return listener
	}
	steps, runner := listen(), listen()
	shared.Serve(steps)
	shared.ServeRegistrations(runner)
	return shared, steps.Addr().String(), runner.Addr().String()
}

func register(t *testing.T, address string, registration Registration) Access {
	t.Helper()
	body, _ := json.Marshal(registration)
	authority, err := SendRegistration(t.Context(), address, http.MethodPut, body)
	if err != nil {
		t.Fatal(err)
	}
	return Access{Authority: string(authority)}
}

func unregister(t *testing.T, address, password string) error {
	t.Helper()
	body, _ := json.Marshal(Unregistration{Password: password})
	_, err := SendRegistration(t.Context(), address, http.MethodDelete, body)
	return err
}

func withPassword(access Access, proxy, password string) Access {
	access.Proxy = (&url.URL{Scheme: "http", User: url.UserPassword("run", password), Host: proxy}).String()
	return access
}

// Each run of a cluster has a token of its own, which the runner registers
// with the proxy, and the proxy fills it in only for that run, until the
// runner removes the run.
func TestARunsTokenIsFilledInOnlyForThatRun(t *testing.T) {
	w := newWorld(t, Options{}, nil)
	_, proxy, registrations := sharedWorld(t, w, map[string]func() (string, error){"API_KEY": fixed(realKey)})
	first, second := randomHex(), randomHex()
	firstToken, secondToken := NewPlaceholder(), NewPlaceholder()
	model := NewPlaceholder()
	access := register(t, registrations, Registration{Password: first, Seconds: 60, Credentials: []Registered{
		{Name: "the forge token", Placeholder: firstToken, Hosts: []string{"forge.example.com"}, Value: "ghs_first"},
		{Name: "API_KEY", Placeholder: model, Hosts: []string{"api.example.com"}},
	}})
	if !x509.NewCertPool().AppendCertsFromPEM([]byte(access.Authority)) {
		t.Fatalf("the registration gave no certificate: %q", access.Authority)
	}
	register(t, registrations, Registration{Password: second, Seconds: 60, Credentials: []Registered{
		{Name: "the forge token", Placeholder: secondToken, Hosts: []string{"forge.example.com"}, Value: "ghs_second"},
	}})
	firstClient, secondClient := clientOf(withPassword(access, proxy, first)), clientOf(withPassword(access, proxy, second))
	bearer := func(token string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
	}

	if status, body := get(t, firstClient, "https://forge.example.com/user", bearer(firstToken)); status != http.StatusOK {
		t.Fatalf("status = %d: %s", status, body)
	}
	if got := (<-w.seen).Header.Get("Authorization"); got != "Bearer ghs_first" {
		t.Fatalf("the forge got %q", got)
	}
	if status, _ := get(t, firstClient, "https://api.example.com/v1", func(r *http.Request) { r.Header.Set("X-Api-Key", model) }); status != http.StatusOK || (<-w.seen).Header.Get("X-Api-Key") != realKey {
		t.Fatal("the proxy did not fill in the key it holds")
	}
	// The second run cannot use the first's token, nor the key it was not given.
	for _, placeholder := range []string{firstToken, model} {
		if status, _ := get(t, secondClient, "https://forge.example.com/user", bearer(placeholder)); status != http.StatusForbidden {
			t.Fatalf("another run's placeholder: status = %d", status)
		}
	}

	if err := unregister(t, registrations, first); err != nil {
		t.Fatal(err)
	}
	if _, err := clientOf(withPassword(access, proxy, first)).Get("https://forge.example.com/user"); err == nil || !strings.Contains(err.Error(), "Proxy Authentication Required") {
		t.Fatalf("a removed run still uses the proxy: %v", err)
	}
	if err := unregister(t, registrations, first); !errors.Is(err, ErrUnknownRun) {
		t.Fatalf("removing a run twice: %v", err)
	}
	if status, _ := get(t, secondClient, "https://forge.example.com/user", bearer(secondToken)); status != http.StatusOK || (<-w.seen).Header.Get("Authorization") != "Bearer ghs_second" {
		t.Fatal("removing one run ended another")
	}
	if len(w.seen) != 0 {
		t.Fatal("a refused request reached the host")
	}
}

// A step reaches the proxy too, but never the registrations, and a
// registration the proxy cannot keep starts no run.
func TestOnlyTheRunnerRegistersARun(t *testing.T) {
	w := newWorld(t, Options{}, nil)
	_, proxy, registrations := sharedWorld(t, w, map[string]func() (string, error){"GH_TOKEN": func() (string, error) { return "", errors.New("no such file") }})
	password := randomHex()
	body, _ := json.Marshal(Registration{Password: password})
	request, _ := http.NewRequest(http.MethodPut, "http://"+proxy+registrationsPath, strings.NewReader(string(body)))
	if response, err := http.DefaultClient.Do(request); err != nil || response.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("the steps' port answered a registration: %v", err)
	}
	for name, registration := range map[string]Registration{
		"a short password":         {Password: "short", Seconds: 60},
		"no lifetime":              {Password: password},
		"a held value it lacks":    {Password: password, Seconds: 60, Credentials: []Registered{{Name: "GH_TOKEN", Placeholder: NewPlaceholder(), Hosts: []string{"forge.example.com"}}}},
		"a value it never held":    {Password: password, Seconds: 60, Credentials: []Registered{{Name: "OTHER", Placeholder: NewPlaceholder(), Hosts: []string{"forge.example.com"}}}},
		"a placeholder of its own": {Password: password, Seconds: 60, Credentials: []Registered{{Name: "token", Placeholder: "guessable", Hosts: []string{"forge.example.com"}, Value: "ghs_x"}}},
		"a value on two lines":     {Password: password, Seconds: 60, Credentials: []Registered{{Name: "token", Placeholder: NewPlaceholder(), Hosts: []string{"forge.example.com"}, Value: "ghs\nx"}}},
	} {
		body, _ := json.Marshal(registration)
		if _, err := SendRegistration(t.Context(), registrations, http.MethodPut, body); err == nil {
			t.Errorf("%s was registered", name)
		}
	}
	register(t, registrations, Registration{Password: password, Seconds: 60})
	body, _ = json.Marshal(Registration{Password: password, Seconds: 60})
	if _, err := SendRegistration(t.Context(), registrations, http.MethodPut, body); err == nil {
		t.Error("a second run took a password in use")
	}
}

// Even an allowed or bound host must be public: a name that points inside the
// cluster would otherwise open it to every run.
func TestASharedProxyReachesOnlyPublicHosts(t *testing.T) {
	shared, err := NewShared([]string{"127.0.0.2"}, nil, nil)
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
