package runner

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// Credentials keeps a runner's credentials out of its steps. Each run's steps
// get placeholders, and the egress proxy, which this process serves, puts the
// values in.
type Credentials struct {
	proxy *egress.Proxy
	// address is where steps reach the proxy.
	address string
	// direct lists the hosts steps reach without it.
	direct     string
	configured []config.Credential
}

// ServeCredentials serves the egress proxy on listener. Steps reach it at
// address, and reach the hosts in direct without it.
func ServeCredentials(configured []config.Credential, options egress.Options, listener net.Listener, address, direct string) (*Credentials, error) {
	proxy, err := egress.New(options)
	if err != nil {
		return nil, err
	}
	proxy.Serve(listener)
	return &Credentials{proxy: proxy, address: address, direct: direct, configured: configured}, nil
}

// Close stops the proxy.
func (c *Credentials) Close() { c.proxy.Close() }

// RunCredentials is what one run holds in place of its credentials.
type RunCredentials struct {
	// Access is how the run's steps use the proxy.
	Access egress.Access
	// Token stands in for the run's forge token. It is empty for a run that
	// names no repository.
	Token string
	// Environment holds each configured credential's variable, with its
	// placeholder.
	Environment []string

	run *egress.Run
	mu  sync.Mutex
	// token is the forge token as it is now, and seen every value the run has
	// had.
	token string
	seen  []string
}

// Open gives a run placeholders for the configured credentials and for token,
// its forge token. Close ends their use.
func (c *Credentials) Open(request runnerv1.RunRequest, token string) (*RunCredentials, error) {
	opened := &RunCredentials{}
	var credentials []egress.Credential
	for _, each := range c.configured {
		placeholder := egress.NewPlaceholder()
		credentials = append(credentials, egress.Credential{Name: each.Name, Placeholder: placeholder, Hosts: each.Hosts, Value: func() (string, error) {
			value, err := each.Value()
			if err == nil {
				opened.see(value)
			}
			return value, err
		}})
		opened.Environment = append(opened.Environment, each.Name+"="+placeholder)
		// A value is masked from the run's first line on.
		if value, err := each.Value(); err == nil {
			opened.see(value)
		}
	}
	plain := false
	if request.Repository != "" {
		repo, err := forge.ParseRepo(request.Repository)
		if err != nil {
			return nil, err
		}
		hosts := forge.StepHosts(repo.Host)
		if api := ForgeEndpoint(request, repo).APIURL; api != "" {
			parsed, err := url.Parse(api)
			if err != nil || parsed.Host == "" {
				return nil, fmt.Errorf("the forge's API root %q is not a URL", api)
			}
			plain = parsed.Scheme == "http"
			port := parsed.Port()
			if port == "" {
				port = map[bool]string{true: "80", false: "443"}[plain]
			}
			hosts = append(hosts, net.JoinHostPort(strings.ToLower(parsed.Hostname()), port))
		}
		opened.Token = egress.NewPlaceholder()
		opened.SetToken(token)
		credentials = append(credentials, egress.Credential{Name: "the forge token", Placeholder: opened.Token, Hosts: hosts, Value: opened.currentToken})
	}
	opened.run = c.proxy.Open(credentials)
	opened.Access = opened.run.Access(c.address)
	opened.Access.Direct, opened.Access.PlainHTTP = c.direct, plain
	return opened, nil
}

// OpenWithout gives a run the proxy and no credential, such as the setup of a
// warm workspace.
func (c *Credentials) OpenWithout() *RunCredentials {
	opened := &RunCredentials{run: c.proxy.Open(nil)}
	opened.Access = opened.run.Access(c.address)
	opened.Access.Direct = c.direct
	return opened
}

// Close ends the run's use of its credentials.
func (c *RunCredentials) Close() { c.run.Close() }

// SetToken makes token the run's forge token from its next request on.
func (c *RunCredentials) SetToken(token string) {
	c.see(token)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.token = token
}

// Refresh asks for a new forge token. The run keeps the one it has when there
// is none to get, which may still be valid, and the error says why.
func (c *RunCredentials) Refresh(ctx context.Context, ask func(context.Context) (string, error)) error {
	token, err := ask(ctx)
	if err == nil && token != "" && !strings.ContainsAny(token, "\r\n\x00") {
		c.SetToken(token)
	}
	return err
}

func (c *RunCredentials) currentToken() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token, nil
}

func (c *RunCredentials) see(value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if value != "" && !slices.Contains(c.seen, value) {
		c.seen = append(c.seen, value)
	}
}

// Secrets are the values the run's credentials have had, which its output and
// report never show.
func (c *RunCredentials) Secrets() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.seen)
}
