package egress

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	registrationsPath = "/runs"
	maxRegistration   = 1 << 20
	// minPassword is the shortest password a run may have, 128 random bits
	// as hex.
	minPassword = 32
)

// NewShared makes the proxy of a cluster, which serves every run of it. A run
// uses it once its runner has registered it (ServeRegistrations). held are
// the values the proxy reads itself, by name, which a registration can bind
// to hosts for one run. It sends HTTPS only, and only to public hosts.
func NewShared(allowed []string, held map[string]func() (string, error), log io.Writer) (*Proxy, error) {
	// An empty list would allow every host.
	proxy, err := New(Options{Log: log, PublicOnly: true, Allowed: append([]string{""}, allowed...)})
	if err != nil {
		return nil, err
	}
	proxy.shared, proxy.held = true, held
	return proxy, nil
}

// Registration is what a runner tells a shared proxy about one of its runs.
type Registration struct {
	// Password is the one the run's steps give the proxy.
	Password string `json:"password"`
	// Seconds is how long the run may last. The proxy ends it then, should
	// the runner never remove it.
	Seconds     int64        `json:"seconds"`
	Credentials []Registered `json:"credentials,omitempty"`
}

// Registered is one credential of a registered run.
type Registered struct {
	Name        string   `json:"name"`
	Placeholder string   `json:"placeholder"`
	Hosts       []string `json:"hosts"`
	// Value is the secret. Without one the proxy reads the value it holds by
	// Name.
	Value string `json:"value,omitempty"`
}

// Unregistration ends a registered run.
type Unregistration struct {
	Password string `json:"password"`
}

// ErrUnknownRun says a shared proxy does not know a run: it ended, or the
// proxy restarted and lost it.
var ErrUnknownRun = errors.New("the egress proxy does not know the run")

// Register opens a run on a shared proxy. It returns the certificate, in PEM,
// that the run's steps trust.
func (p *Proxy) Register(registration Registration) ([]byte, error) {
	if len(registration.Password) < minPassword || strings.ContainsAny(registration.Password, ":@/ \r\n") {
		return nil, errors.New("a run's password must be 32 characters or more, with no separator")
	}
	if registration.Seconds <= 0 {
		return nil, errors.New("a run needs a lifetime")
	}
	credentials := make([]Credential, 0, len(registration.Credentials))
	for _, each := range registration.Credentials {
		credential, err := p.credentialOf(each)
		if err != nil {
			return nil, err
		}
		credentials = append(credentials, credential)
	}
	p.mu.Lock()
	_, taken := p.runs[registration.Password]
	p.mu.Unlock()
	if taken {
		return nil, errors.New("a run with this password is registered already")
	}
	run := p.open(registration.Password, credentials)
	ends := time.AfterFunc(time.Duration(registration.Seconds)*time.Second, run.Close)
	context.AfterFunc(run.ctx, func() { ends.Stop() })
	return p.authority.pem(), nil
}

func (p *Proxy) credentialOf(registered Registered) (Credential, error) {
	if placeholderShape.FindString(registered.Placeholder) != registered.Placeholder || len(registered.Hosts) == 0 {
		return Credential{}, fmt.Errorf("%s needs a placeholder that NewPlaceholder made and at least one host", registered.Name)
	}
	credential := Credential{Name: registered.Name, Placeholder: registered.Placeholder, Hosts: registered.Hosts}
	if registered.Value != "" {
		credential.Value = func() (string, error) { return registered.Value, nil }
	} else if credential.Value = p.held[registered.Name]; credential.Value == nil {
		return Credential{}, fmt.Errorf("the egress proxy holds no %s; run jidoka kubernetes install again", registered.Name)
	}
	// One the proxy cannot use now fails the run at its start, not at its
	// first request.
	if _, err := resolve([]Credential{credential}); err != nil {
		return Credential{}, err
	}
	return credential, nil
}

// Unregister ends a registered run and every connection it has open.
func (p *Proxy) Unregister(password string) error {
	p.mu.Lock()
	run := p.runs[password]
	p.mu.Unlock()
	if run == nil {
		return ErrUnknownRun
	}
	run.Close()
	return nil
}

// ServeRegistrations serves Register and Unregister on listener, which only
// the runner may reach: never a run's steps, which reach the proxy too.
func (p *Proxy) ServeRegistrations(listener net.Listener) {
	server := &http.Server{ReadHeaderTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != registrationsPath {
			http.NotFound(w, r)
			return
		}
		body := io.LimitReader(r.Body, maxRegistration)
		switch r.Method {
		case http.MethodPut:
			var registration Registration
			if err := json.NewDecoder(body).Decode(&registration); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			authority, err := p.Register(registration)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			_, _ = w.Write(authority)
		case http.MethodDelete:
			var ended Unregistration
			if err := json.NewDecoder(body).Decode(&ended); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if err := p.Unregister(ended.Password); err != nil {
				http.Error(w, err.Error(), http.StatusGone)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "PUT or DELETE only", http.StatusMethodNotAllowed)
		}
	})}
	go func() { _ = server.Serve(listener) }()
	p.closers = append(p.closers, server.Close)
}

// SendRegistration sends what a runner asks of a shared proxy, a Registration
// with PUT or an Unregistration with DELETE, to the proxy's ServeRegistrations
// at address, a host and port. It returns the answer's body.
func SendRegistration(ctx context.Context, address, method string, body []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, "http://"+address+registrationsPath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(response.Body, maxAuthority))
	if err != nil {
		return nil, err
	}
	switch response.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		return answer, nil
	case http.StatusGone:
		return nil, ErrUnknownRun
	}
	return nil, errors.New(strings.TrimSpace(string(answer)))
}

const maxAuthority = 64 << 10

// NewPassword is a random password for a run to give a shared proxy.
func NewPassword() string { return randomHex() }
