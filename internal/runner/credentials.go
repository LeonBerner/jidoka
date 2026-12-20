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
	proxy      *egress.Proxy
	address    string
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

func (c *Credentials) Close() { c.proxy.Close() }

type RunCredentials struct {
	Access egress.Access
	// Token stands in for the run's forge token. It is empty for a run that
	// names no repository.
	Token string
	// Agent stands in for the token the run's agents get, which only reads. It
	// is empty when the run has none.
	Agent string
	// Read stands in for the token of each repository in the request's Read, in
	// its order.
	Read []string
	// Environment holds each configured credential's variable, with its
	// placeholder.
	Environment []string

	run *egress.Run
	mu  sync.Mutex
	// token is the forge token as it is now, and agent the agents' token. read
	// is the token of each repository the run may read, by its name. seen is
	// every value the run had.
	token string
	agent string
	read  map[string]string
	seen  []string
}

// forgeHosts are the hosts a token for repo is bound to, and whether its forge is
// reached over plain HTTP.
func forgeHosts(repo forge.RepoRef, endpoint forge.Endpoint) (hosts []string, plain bool, err error) {
	hosts = forge.StepHosts(repo.Host)
	if endpoint.APIURL == "" {
		return hosts, false, nil
	}
	parsed, err := url.Parse(endpoint.APIURL)
	if err != nil || parsed.Host == "" {
		return nil, false, fmt.Errorf("the forge's API root %q is not a URL", endpoint.APIURL)
	}
	plain = parsed.Scheme == "http"
	port := parsed.Port()
	if port == "" {
		port = map[bool]string{true: "80", false: "443"}[plain]
	}
	return append(hosts, net.JoinHostPort(strings.ToLower(parsed.Hostname()), port)), plain, nil
}

// TokenHosts are the hosts a run's forge token is bound to, nil for a run
// that names no repository. It also returns the hosts the token of each
// repository in request.Read is bound to, in its order. plain says whether a
// forge of the run is reached over plain HTTP.
func TokenHosts(request runnerv1.RunRequest) (token []string, read [][]string, plain bool, err error) {
	if request.Repository != "" {
		repo, err := forge.ParseRepo(request.Repository)
		if err != nil {
			return nil, nil, false, err
		}
		if token, plain, err = forgeHosts(repo, ForgeEndpoint(request, repo)); err != nil {
			return nil, nil, false, err
		}
	}
	for _, each := range request.Read {
		repo, err := forge.ParseRepo(each.Repository)
		if err != nil {
			return nil, nil, false, err
		}
		hosts, overHTTP, err := forgeHosts(repo, readEndpoint(each, repo))
		if err != nil {
			return nil, nil, false, err
		}
		read, plain = append(read, hosts), plain || overHTTP
	}
	return token, read, plain, nil
}

// ReadsWithFallback reports whether the runner's own GH_TOKEN stands in for
// the token of a repository the run may read, when it came without one. It
// does so only on GitHub.
func ReadsWithFallback(each runnerv1.ReadRepository) bool {
	repo, err := forge.ParseRepo(each.Repository)
	return err == nil && readEndpoint(each, repo).Kind == forge.KindGitHub
}

// Open gives a run placeholders for the configured credentials and for its
// tokens, as RunTokens gives them. The tokens are its forge token, its agents'
// token when it has one, and one for each repository in request.Read. Each has a placeholder
// of its own, even when they go to the same host. Close ends their use.
func (c *Credentials) Open(request runnerv1.RunRequest, tokens Tokens) (*RunCredentials, error) {
	opened := &RunCredentials{read: map[string]string{}}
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
	tokenHosts, readHosts, plain, err := TokenHosts(request)
	if err != nil {
		return nil, err
	}
	if request.Repository != "" {
		opened.Token = egress.NewPlaceholder()
		opened.SetToken(tokens.Forge)
		credentials = append(credentials, egress.Credential{Name: "the forge token", Placeholder: opened.Token, Hosts: tokenHosts, Value: opened.currentToken})
		if tokens.Agent != "" {
			opened.Agent = egress.NewPlaceholder()
			opened.setAgent(tokens.Agent)
			credentials = append(credentials, egress.Credential{Name: "the agents' forge token", Placeholder: opened.Agent, Hosts: tokenHosts, Value: func() (string, error) {
				opened.mu.Lock()
				defer opened.mu.Unlock()
				return opened.agent, nil
			}})
		}
	}
	if len(tokens.Read) != len(request.Read) {
		return nil, fmt.Errorf("%d tokens for the %d repositories the run may read", len(tokens.Read), len(request.Read))
	}
	for index, each := range request.Read {
		placeholder := egress.NewPlaceholder()
		opened.Read = append(opened.Read, placeholder)
		opened.setRead(each.Repository, tokens.Read[index])
		credentials = append(credentials, egress.Credential{Name: "the token to read " + each.Repository, Placeholder: placeholder, Hosts: readHosts[index], Value: func() (string, error) {
			opened.mu.Lock()
			defer opened.mu.Unlock()
			return opened.read[each.Repository], nil
		}})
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

func (c *RunCredentials) Close() { c.run.Close() }

// The new token applies from the run's next request on.
func (c *RunCredentials) SetToken(token string) {
	c.see(token)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.token = token
}

func (c *RunCredentials) setAgent(token string) {
	c.see(token)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.agent = token
}

func (c *RunCredentials) setRead(repository, token string) {
	c.see(token)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.read[repository] = token
}

// Refresh asks for new forge tokens. The run keeps each it has when there is
// no new one to get, which may still be valid, and the error says why.
func (c *RunCredentials) Refresh(ctx context.Context, ask func(context.Context) (runnerv1.RefreshedToken, error)) error {
	fresh, err := ask(ctx)
	if err != nil {
		return err
	}
	valid := func(token string) bool { return token != "" && !strings.ContainsAny(token, "\r\n\x00") }
	if valid(fresh.Token) {
		c.SetToken(fresh.Token)
	}
	// A run that started without an agents' token has no placeholder for one.
	if c.Agent != "" && valid(fresh.Agent) {
		c.setAgent(fresh.Agent)
	}
	for repository, token := range fresh.Read {
		if valid(token) {
			c.setRead(repository, token)
		}
	}
	return nil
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
