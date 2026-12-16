package dockerrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
)

const (
	defaultNetwork = "bridge"
	// hostName is what a container calls the machine Docker runs on, when
	// Docker runs in a virtual machine there.
	hostName = "host.docker.internal"
)

// ListenForSteps listens where the containers on docker.network reach this
// process, and returns the address they use. On Linux that is the network's
// own gateway, an address of this host that an internal network reaches too.
// On macOS the gateway is inside Docker's virtual machine, so containers come
// through it to the loopback address. log gets a warning when the network lets
// a container go around the proxy that docker.allowed_hosts relies on.
func (c Connector) ListenForSteps(ctx context.Context, log io.Writer) (net.Listener, string, error) {
	name := c.Config.WithDefaults().Network
	if name == "" {
		name = defaultNetwork
	}
	inspectCtx, cancel := context.WithTimeout(ctx, runtimeCheckTimeout)
	defer cancel()
	out, err := c.command(inspectCtx, nil, 1<<20, "network", "inspect", "--format", "{{json .}}", name)
	if err != nil {
		return nil, "", fmt.Errorf("docker.network %s: %w", name, err)
	}
	var network struct {
		Driver   string
		Internal bool
		IPAM     struct {
			Config []struct{ Subnet, Gateway string }
		}
	}
	if err := json.Unmarshal(out, &network); err != nil {
		return nil, "", fmt.Errorf("docker.network %s: read what docker network inspect says: %w", name, err)
	}
	if network.Driver == "null" {
		return nil, "", fmt.Errorf("docker.network %s: a container on it reaches nothing, the runner's egress proxy included", name)
	}
	if len(c.Config.AllowedHosts) > 0 && !network.Internal {
		fmt.Fprintf(log, "jidoka: warning: docker.allowed_hosts limits only what goes through the runner's egress proxy, and a container on docker.network %s can reach other hosts without it; use a network made with docker network create --internal (docs/runners.md#network)\n", name)
	}
	if c.osName() == "darwin" {
		if network.Internal {
			return nil, "", fmt.Errorf("docker.network %s: on macOS a container on an internal network cannot reach the runner's egress proxy; use a network that is not internal, or run the runner on Linux", name)
		}
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, "", err
		}
		_, port, _ := net.SplitHostPort(listener.Addr().String())
		return listener, net.JoinHostPort(hostName, port), nil
	}
	gateway := "127.0.0.1"
	if network.Driver != "host" {
		gateway = ""
		for _, each := range network.IPAM.Config {
			if gateway = gatewayOf(each.Subnet, each.Gateway); gateway != "" {
				break
			}
		}
		if gateway == "" {
			return nil, "", fmt.Errorf("docker.network %s has no IPv4 gateway, where the runner serves its egress proxy; use a bridge network", name)
		}
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(gateway, "0"))
	if err != nil {
		return nil, "", errors.Join(fmt.Errorf("docker.network %s: the runner must run on the machine Docker runs on, outside a container, to serve its egress proxy at the network's gateway", name), err)
	}
	return listener, listener.Addr().String(), nil
}

// gatewayOf is a network's IPv4 gateway, or "". Docker gives a network that
// names none its first address.
func gatewayOf(subnet, gateway string) string {
	gateway, _, _ = strings.Cut(gateway, "/")
	if address, err := netip.ParseAddr(gateway); err == nil && address.Is4() {
		return address.String()
	}
	prefix, err := netip.ParsePrefix(subnet)
	if gateway != "" || err != nil || !prefix.Addr().Is4() {
		return ""
	}
	return prefix.Masked().Addr().Next().String()
}
