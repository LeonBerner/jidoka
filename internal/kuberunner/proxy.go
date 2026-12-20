package kuberunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/egress"
)

const (
	egressName           = "jidoka-egress"
	credentialsDirectory = "/credentials"
	forgeTokenDirectory  = "/forge"
	proxyAddress         = ":3128"
	registrationsAddress = "127.0.0.1:3129"
	credentialFlag       = "--credential="
)

// proxyCommand is what the egress proxy's Pod runs. It names each credential,
// never a value.
func (c Connector) proxyCommand() []string {
	command := []string{"jidoka", "kubernetes", "proxy", "--allow=" + strings.Join(allowedHosts(c.Config.AllowedHosts), ",")}
	return append(command, c.credentialFlags()...)
}

func (c Connector) credentialFlags() []string {
	var flags []string
	for _, credential := range c.Credentials {
		flags = append(flags, credentialFlag+credential.Name)
	}
	return flags
}

func ServeProxy(ctx context.Context, allowed, credentials []string, log io.Writer) error {
	held := map[string]func() (string, error){
		config.GitHubTokenEnv: config.Credential{Name: config.GitHubTokenEnv, File: path.Join(forgeTokenDirectory, config.GitHubTokenEnv)}.Value,
	}
	for _, name := range credentials {
		if name == "" || name != path.Base(name) || strings.Contains(name, "=") {
			return fmt.Errorf("--credential %q is not the name of a key", name)
		}
		held[name] = config.Credential{Name: name, File: path.Join(credentialsDirectory, name)}.Value
	}
	proxy, err := egress.NewShared(allowed, held, log)
	if err != nil {
		return err
	}
	defer proxy.Close()
	steps, err := net.Listen("tcp", proxyAddress)
	if err != nil {
		return err
	}
	runner, err := net.Listen("tcp", registrationsAddress)
	if err != nil {
		steps.Close()
		return err
	}
	proxy.Serve(steps)
	proxy.ServeRegistrations(runner)
	<-ctx.Done()
	return nil
}

func Register(ctx context.Context, input io.Reader, output io.Writer) error {
	var registrations []egress.Registration
	if err := json.NewDecoder(io.LimitReader(input, 1<<20)).Decode(&registrations); err != nil {
		return err
	}
	var authority []byte
	for index, each := range registrations {
		body, _ := json.Marshal(each)
		answer, err := egress.SendRegistration(ctx, registrationsAddress, http.MethodPut, body)
		if err != nil {
			for _, sent := range registrations[:index] {
				body, _ := json.Marshal(egress.Unregistration{Password: sent.Password})
				_, _ = egress.SendRegistration(ctx, registrationsAddress, http.MethodDelete, body)
			}
			return err
		}
		authority = answer
	}
	_, err := output.Write(authority)
	return err
}

func Unregister(ctx context.Context, input io.Reader) error {
	var ended []egress.Unregistration
	if err := json.NewDecoder(io.LimitReader(input, 1<<20)).Decode(&ended); err != nil {
		return err
	}
	var unknown bool
	for _, each := range ended {
		body, _ := json.Marshal(each)
		_, err := egress.SendRegistration(ctx, registrationsAddress, http.MethodDelete, body)
		switch {
		case errors.Is(err, egress.ErrUnknownRun):
			unknown = true
		case err != nil:
			return err
		}
	}
	if unknown {
		return errors.New(errUnknownRunLine)
	}
	return nil
}

// errUnknownRunLine is what Unregister says when the proxy does not know a
// run, so the runner tells it from a failed kubectl.
const errUnknownRunLine = "jidoka: the egress proxy does not know the run"

func (c Connector) checkProxy(deployment map[string]any) error {
	var installed []string
	command, _ := firstContainer(deployment)["command"].([]any)
	for _, each := range command {
		if argument, _ := each.(string); strings.HasPrefix(argument, credentialFlag) {
			installed = append(installed, argument)
		}
	}
	if !slices.Equal(installed, c.credentialFlags()) {
		return errors.New("the sandbox egress proxy does not have the credentials that runner.yaml names; run jidoka kubernetes install again")
	}
	return nil
}

func firstContainer(deployment map[string]any) map[string]any {
	object := deployment
	for _, name := range []string{"spec", "template", "spec"} {
		object, _ = object[name].(map[string]any)
	}
	containers, _ := object["containers"].([]any)
	if len(containers) == 0 {
		return nil
	}
	container, _ := containers[0].(map[string]any)
	return container
}
