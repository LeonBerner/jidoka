package kuberunner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"path"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/egress"
)

const (
	egressName = "jidoka-egress"
	// credentialsDirectory is where the egress proxy's Pod mounts the Secret.
	// Kubernetes updates the files when the Secret changes.
	credentialsDirectory = "/credentials"
	proxyAddress         = ":3128"
	credentialFlag       = "--credential="
)

// proxyCommand is what the egress proxy's Pod runs. It names each credential
// and its hosts, never a value.
func (c Connector) proxyCommand() []string {
	command := []string{"jidoka", "kubernetes", "proxy", "--allow=" + strings.Join(allowedHosts(c.Config.AllowedHosts), ",")}
	return append(command, c.credentialFlags()...)
}

func (c Connector) credentialFlags() []string {
	var flags []string
	for _, credential := range c.Credentials {
		flags = append(flags, credentialFlag+credential.Name+"="+strings.Join(credential.Hosts, ","))
	}
	return flags
}

// ServeProxy serves the cluster's egress proxy until ctx ends. Each of
// credentials is <name>=<host>,<host>, whose value the Secret holds.
func ServeProxy(ctx context.Context, allowed, credentials []string, log io.Writer) error {
	var kept []egress.Credential
	for _, each := range credentials {
		name, hosts, ok := strings.Cut(each, "=")
		if !ok || name == "" || hosts == "" || name != path.Base(name) {
			return fmt.Errorf("--credential %q is not <name>=<host>,<host>", each)
		}
		credential := config.Credential{Name: name, File: path.Join(credentialsDirectory, name)}
		kept = append(kept, egress.Credential{Name: name, Placeholder: egress.SharedPlaceholder(name), Hosts: strings.Split(hosts, ","), Value: credential.Value})
	}
	proxy, err := egress.NewShared(allowed, kept, log)
	if err != nil {
		return err
	}
	defer proxy.Close()
	listener, err := net.Listen("tcp", proxyAddress)
	if err != nil {
		return err
	}
	proxy.Serve(listener)
	<-ctx.Done()
	return nil
}

// checkProxy reports whether the installed egress proxy has exactly this
// runner's credentials. It would send a placeholder it does not know as it is,
// and still fill in one that runner.yaml no longer names.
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

// firstContainer is the first container of a Deployment's Pods.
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
