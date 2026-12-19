package kuberunner

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// registeredRun is a run the egress proxy holds the credentials of. Its Pod
// gets pod: placeholders in place of every token and key, and the password
// that picks them.
type registeredRun struct {
	password     string
	pod          podRequest
	registration egress.Registration
}

// errRestartedProxy says why a run whose proxy lost it may have failed.
var errRestartedProxy = errors.New("the egress proxy restarted during the run and lost its credentials and certificate; run the job again")

// newRun is what the egress proxy holds for request for as long as timeout:
// its forge tokens and, with keys, the credentials in runner.yaml. A token the
// run came without is the Secret's GH_TOKEN, which only the proxy holds.
// register sends it.
func (c Connector) newRun(request runnerv1.RunRequest, keys bool, timeout time.Duration) (registeredRun, error) {
	run := registeredRun{password: egress.NewPassword()}
	registration := egress.Registration{Password: run.password, Seconds: deadline(timeout)}
	if keys {
		for _, credential := range c.Credentials {
			placeholder := egress.NewPlaceholder()
			registration.Credentials = append(registration.Credentials, egress.Registered{Name: credential.Name, Placeholder: placeholder, Hosts: credential.Hosts})
			run.pod.Environment = append(run.pod.Environment, credential.Name+"="+placeholder)
		}
	}
	token, read, plain, err := runner.TokenHosts(request)
	if err != nil {
		return registeredRun{}, err
	}
	if plain {
		return registeredRun{}, errors.New("a Kubernetes run reaches its forge over HTTPS only")
	}
	// held stands in for a token the run came without: the proxy's GH_TOKEN.
	bind := func(name, value string, hosts []string) string {
		placeholder := egress.NewPlaceholder()
		if value == "" {
			name = config.GitHubTokenEnv
		}
		registration.Credentials = append(registration.Credentials, egress.Registered{Name: name, Placeholder: placeholder, Hosts: hosts, Value: value})
		return placeholder
	}
	if request.Repository != "" {
		request.ForgeToken = bind("the forge token", request.ForgeToken, token)
		// The proxy's GH_TOKEN has no token that only reads beside it, so a
		// run without one of its own keeps the agents on the token that writes.
		if request.AgentToken != "" {
			request.AgentToken = bind("the agents' forge token", request.AgentToken, token)
		}
	}
	request.Read = slices.Clone(request.Read)
	for index, each := range request.Read {
		if each.Token == "" && !runner.ReadsWithFallback(each) {
			return registeredRun{}, fmt.Errorf("no token to read %s: %w", each.Repository, runner.ErrNoForgeToken)
		}
		request.Read[index].Token = bind("the token to read "+each.Repository, each.Token, read[index])
	}
	run.pod.RunRequest, run.registration = request, registration
	return run, nil
}

// register registers runs with the egress proxy, in one call to it, and gives
// each the access its Pod gets.
func (c Connector) register(ctx context.Context, runs ...*registeredRun) error {
	proxy, err := url.Parse(c.Config.ProxyURL)
	if err != nil || proxy.Host == "" {
		return fmt.Errorf("kubernetes.proxy_url %q is not a URL", c.Config.ProxyURL)
	}
	registrations := make([]egress.Registration, 0, len(runs))
	for _, run := range runs {
		registrations = append(registrations, run.registration)
	}
	body, err := json.Marshal(registrations)
	if err != nil {
		return err
	}
	authority, err := c.command(ctx, bytes.NewReader(body), 1<<16, "exec", "-i", "deploy/"+egressName, "-c", "proxy", "--", "jidoka", "kubernetes", "register")
	if err != nil {
		if strings.Contains(err.Error(), config.GitHubTokenEnv) {
			return fmt.Errorf("the run came without a forge token and the Secret %s holds no GH_TOKEN; give the control plane a GitHub App or add GH_TOKEN to the Secret: %w", c.Config.Secret, err)
		}
		return err
	}
	if !x509.NewCertPool().AppendCertsFromPEM(authority) {
		return errors.New("the egress proxy gave no certificate; run jidoka kubernetes install again")
	}
	for _, run := range runs {
		withPassword := *proxy
		withPassword.User = url.UserPassword("run", run.password)
		run.pod.Access = egress.Access{Proxy: withPassword.String(), Authority: string(authority), Direct: "localhost,127.0.0.1,::1"}
	}
	return nil
}

// unregister ends the runs' use of the egress proxy, in one call to it. It
// returns errRestartedProxy when the proxy no longer knew one.
func (c Connector) unregister(runs ...registeredRun) error {
	cleanup, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	ended := make([]egress.Unregistration, 0, len(runs))
	for _, run := range runs {
		ended = append(ended, egress.Unregistration{Password: run.password})
	}
	body, err := json.Marshal(ended)
	if err != nil {
		return err
	}
	for {
		_, err := c.command(cleanup, bytes.NewReader(body), 1<<10, "exec", "-i", "deploy/"+egressName, "-c", "proxy", "--", "jidoka", "kubernetes", "unregister")
		switch {
		case err == nil:
			return nil
		case strings.Contains(err.Error(), errUnknownRunLine):
			return errRestartedProxy
		}
		if wait(cleanup) != nil {
			return fmt.Errorf("the egress proxy may still let the run's steps use its credentials until the run's deadline: %w", err)
		}
	}
}
