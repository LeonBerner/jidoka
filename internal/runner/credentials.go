package runner

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/egress"
	"github.com/LeonBerner/tsune/internal/forge"
)

// Credentials keeps a runner's credentials out of its steps. Each run's steps
// get placeholders, and the egress proxy, which this process serves, puts the
// values in.
type Credentials struct {
	proxy      *egress.Proxy
	address    string
	direct     string
	configured []Credential
	everyTool  bool
}

func ServeCredentials(configured []Credential, options egress.Options, listener net.Listener, address, direct string, everyTool bool) (*Credentials, error) {
	proxy, err := egress.New(options)
	if err != nil {
		return nil, err
	}
	proxy.Serve(listener)
	return &Credentials{proxy: proxy, address: address, direct: direct, configured: configured, everyTool: everyTool}, nil
}

func (c *Credentials) Close() { c.proxy.Close() }

func (c *Credentials) access(run *egress.Run, bound []string, plain bool) egress.Access {
	access := run.Access(c.address)
	access.Direct, access.PlainHTTP = c.direct, plain
	if c.everyTool {
		access.EveryTool, access.Direct = true, directLoopback(bound)
	}
	return access
}

// A tool that goes around the proxy sends a placeholder, so a host that gets a
// credential is left out. Tools read localhost as each name below it too.
func directLoopback(bound []string) string {
	// Node reads the names below localhost, and Python ::1, only in the second form.
	forms := map[string]string{"localhost": "localhost,.localhost", "::1": "::1,[::1]"}
	var direct []string
	for _, host := range []string{"localhost", "127.0.0.1", "0.0.0.0", "::1"} {
		if !slices.ContainsFunc(bound, func(each string) bool { return isOrBelow(each, host) }) {
			direct = append(direct, cmp.Or(forms[host], host))
		}
	}
	return strings.Join(direct, ",")
}

func isOrBelow(bound, host string) bool {
	parsed, err := url.Parse("https://" + strings.TrimPrefix(bound, "http://"))
	if err != nil {
		return false
	}
	name := strings.TrimSuffix(parsed.Hostname(), ".")
	return name == host || strings.HasSuffix(name, "."+host)
}

type RunCredentials struct {
	Access      egress.Access
	Token       string
	Agent       string
	Read        []string
	Environment []string

	run   *egress.Run
	mu    sync.Mutex
	token string
	agent string
	read  map[string]string
	seen  []string
}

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
	host := net.JoinHostPort(strings.ToLower(parsed.Hostname()), port)
	if plain {
		host = "http://" + host
	}
	return append(hosts, host), plain, nil
}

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

func ReadsWithFallback(each runnerv1.ReadRepository) bool {
	repo, err := forge.ParseRepo(each.Repository)
	return err == nil && readEndpoint(each, repo).Kind == forge.KindGitHub
}

// Each token has a placeholder of its own, even when two go to the same host.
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
	var bound []string
	for _, each := range credentials {
		bound = append(bound, each.Hosts...)
	}
	opened.run = c.proxy.Open(credentials)
	opened.Access = c.access(opened.run, bound, plain)
	return opened, nil
}

func (c *Credentials) OpenWithout() *RunCredentials {
	opened := &RunCredentials{run: c.proxy.Open(nil)}
	opened.Access = c.access(opened.run, nil, false)
	return opened
}

func (c *RunCredentials) Close() { c.run.Close() }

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

func (c *RunCredentials) Secrets() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.seen)
}
