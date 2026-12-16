package config

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// Credential is a secret the runner keeps from its steps, and the hosts that
// may receive it.
type Credential struct {
	// Name is the variable a step sees, which holds a placeholder. Without
	// File, the value is in the runner's own variable of the same name.
	Name string `yaml:"name"`
	// Hosts are the HTTPS hosts the value goes to, each with an optional port.
	Hosts []string `yaml:"hosts"`
	// File holds the value. On Kubernetes the value is the key Name of the
	// Secret instead. It is read at each use, so a new value applies
	// without a restart.
	File string `yaml:"file"`
}

// Value reads the secret, which is one line.
func (c Credential) Value() (string, error) {
	value, source := os.Getenv(c.Name), "the variable "+c.Name
	if c.File != "" {
		body, err := os.ReadFile(c.File)
		if err != nil {
			return "", err
		}
		value, source = string(body), c.File
	}
	value = strings.TrimSpace(value)
	switch {
	case value == "" && c.File == "":
		return "", fmt.Errorf("%s is not set; export it or name a file that holds it with file, remove it from credentials in runner.yaml, or set login: true there to use the logins on this machine", c.Name)
	case value == "":
		return "", fmt.Errorf("%s is empty", source)
	case strings.ContainsAny(value, "\r\n\x00"):
		return "", fmt.Errorf("%s holds more than one line", source)
	}
	return value, nil
}

// checkCredentials checks each credential's name and hosts, and resolves its
// file. It reads no value: NewLocal and NewDocker do, when the runner starts, and
// a Kubernetes runner never does.
func (r *Runner) checkCredentials() error {
	if len(r.Credentials) > 0 && r.E2B != nil {
		return errors.New("credentials: an E2B runner cannot keep credentials from its steps; use env")
	}
	seen := map[string]bool{}
	for index := range r.Credentials {
		credential := &r.Credentials[index]
		name := credential.Name
		switch {
		case !environmentName.MatchString(name):
			return fmt.Errorf("credentials: invalid environment variable name %q", name)
		case seen[name]:
			return fmt.Errorf("credentials: %s is listed twice", name)
		case slices.Contains(r.EffectiveEnv(), name):
			return fmt.Errorf("credentials: %s is in env too, which gives every step its value; remove it from env", name)
		case name == GitHubTokenEnv || name == "GITHUB_TOKEN" || strings.HasPrefix(name, "JIDOKA_"):
			return fmt.Errorf("credentials: Jidoka sets %s itself; the forge token already stays with the runner, so remove it", name)
		case r.Kubernetes != nil && credential.File != "":
			return fmt.Errorf("credentials: %s: a Kubernetes runner reads it from the key %s of the Secret %s; remove file", name, name, r.Kubernetes.Secret)
		case len(credential.Hosts) == 0:
			return fmt.Errorf("credentials: %s needs hosts, the hosts that may receive it, such as [api.anthropic.com]", name)
		}
		seen[name] = true
		for position, host := range credential.Hosts {
			host = strings.ToLower(strings.TrimSpace(host))
			if !forge.ValidHost(host) {
				return fmt.Errorf("credentials: %s: %q is not a host name; a wildcard or a URL does not work here", name, host)
			}
			if r.Kubernetes != nil && strings.Contains(host, ":") {
				return fmt.Errorf("credentials: %s: %q: the cluster's egress proxy reaches only port 443; remove the port", name, host)
			}
			credential.Hosts[position] = host
		}
		if credential.File != "" {
			path, err := resolveConfigPath(credential.File, r.configDir)
			if err != nil {
				return fmt.Errorf("credentials: %s: %w", name, err)
			}
			credential.File = path
		}
	}
	return nil
}

// CheckCredentials reads every credential once, so a runner that cannot give
// one to its proxy fails when it starts.
func (r Runner) CheckCredentials() error {
	var failed []error
	for _, credential := range r.Credentials {
		if _, err := credential.Value(); err != nil {
			failed = append(failed, fmt.Errorf("credentials: %w", err))
		}
	}
	return errors.Join(failed...)
}
