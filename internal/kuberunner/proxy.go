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
	egressName = "jidoka-egress"
	// credentialsDirectory is where the egress proxy's Pod mounts the keys in
	// credentials, and forgeTokenDirectory the Secret's GH_TOKEN, if it has
	// one. Kubernetes updates the files when the Secret changes.
	credentialsDirectory = "/credentials"
	forgeTokenDirectory  = "/forge"
	proxyAddress         = ":3128"
	// registrationsAddress is where the runner registers its runs, through
	// kubectl exec. Only the proxy's own Pod reaches it.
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

// ServeProxy serves the cluster's egress proxy until ctx ends. It holds the
// value of each name in credentials and the Secret's GH_TOKEN, as files, and
// fills them in for the runs the runner registers.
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

// Register is jidoka kubernetes register, which the runner runs in the egress
// proxy's Pod. It passes each egress.Registration of the list on input to the
// proxy, or none when one fails, and writes the certificate the runs trust to
// output.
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

// Unregister is jidoka kubernetes unregister, which ends each run of the list
// of egress.Unregistration on input. It says when the proxy knew one not.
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

// checkProxy reports whether the installed egress proxy holds exactly this
// runner's credentials. One it lacks would start no run, and one it still
// holds would wait in the cluster for nothing.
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
