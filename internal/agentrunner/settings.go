package agentrunner

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/dockerrunner"
	"github.com/LeonBerner/tsune/internal/egress"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/kuberunner"
	"github.com/LeonBerner/tsune/internal/runner"
	"github.com/LeonBerner/tsune/internal/sandbox"
	"github.com/LeonBerner/tsune/internal/step/contract"
	"github.com/LeonBerner/tsune/internal/strictyaml"
	"go.yaml.in/yaml/v3"
)

const (
	defaultDataDirectory = "state/runner"
	defaultTokenFile     = "state/runner.token"
	defaultControlPlane  = "http://127.0.0.1:7331"
	maxTokenBytes        = 8 << 10
	reachSetting         = "sandbox.reach"
)

var goos = runtime.GOOS

var sandboxes = map[string]string{"darwin": "seatbelt", "linux": "bubblewrap"}

type Settings struct {
	Kubernetes     *kuberunner.Settings   `yaml:"kubernetes"`
	Docker         *dockerrunner.Settings `yaml:"docker"`
	Env            []string               `yaml:"env"`
	Credentials    []runner.Credential    `yaml:"credentials"`
	Labels         []string               `yaml:"labels"`
	ACP            []string               `yaml:"acp"`
	Sandbox        Sandbox                `yaml:"sandbox"`
	Login          Login                  `yaml:"login"`
	WarmWorkspaces bool                   `yaml:"warm_workspaces"`
	StepUsers      []string               `yaml:"step_users"`
	ControlPlane   string                 `yaml:"control_plane"`
	TokenFile      string                 `yaml:"token_file"`
	DataDirectory  string                 `yaml:"data_directory"`
	Slots          int                    `yaml:"slots"`
}

type Login struct {
	Enabled bool
	Copy    []string
}

func (l *Login) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return node.Decode(&l.Enabled)
	}
	var unknown []string
	for index := 0; index+1 < len(node.Content); index += 2 {
		if key := node.Content[index]; key.Value != "copy" {
			unknown = append(unknown, fmt.Sprintf("line %d: field %s not found in type agentrunner.Login", key.Line, key.Value))
		}
	}
	if len(unknown) > 0 {
		return &yaml.TypeError{Errors: unknown}
	}
	var block struct {
		Copy []string `yaml:"copy"`
	}
	if err := node.Decode(&block); err != nil {
		return err
	}
	*l = Login{Enabled: true, Copy: block.Copy}
	return nil
}

type Sandbox struct {
	Enabled bool     `yaml:"enabled"`
	Read    []string `yaml:"read"`
	Write   []string `yaml:"write"`
	Reach   []string `yaml:"reach"`
	Deny    []string `yaml:"deny"`
	// Unwritable is for the program that starts the runner, and not a setting of a person.
	Unwritable []string `yaml:"-"`
}

func (s Settings) Token() (string, error) { return readToken(s.TokenFile) }

func (s Settings) Kind() string {
	switch {
	case s.Kubernetes != nil:
		return "kubernetes"
	case s.Docker != nil && s.Docker.Runtime != "":
		return fmt.Sprintf("docker (%s)", s.Docker.Runtime)
	case s.Docker != nil:
		return "docker"
	case s.Sandbox.Enabled:
		return "local (" + sandboxes[goos] + ")"
	}
	return "local"
}

func (s Settings) Isolation() runnerv1.Isolation {
	switch {
	case s.Kubernetes != nil:
		return runnerv1.IsolationGVisor
	case s.Docker != nil && s.Docker.Runtime == "runsc":
		return runnerv1.IsolationGVisor
	case s.Docker != nil:
		return runnerv1.IsolationContainer
	case s.Sandbox.Enabled:
		return runnerv1.IsolationProcess
	}
	return runnerv1.IsolationNone
}

func (s Settings) Local() bool { return s.Kubernetes == nil && s.Docker == nil }

func (s Settings) Harnesses() []string { return []string{"steps"} }

func (s Settings) EffectiveEnv() []string {
	if s.Docker == nil || len(s.Docker.Env) == 0 {
		return append([]string(nil), s.Env...)
	}
	seen := make(map[string]struct{}, len(s.Env)+len(s.Docker.Env))
	merged := make([]string, 0, len(s.Env)+len(s.Docker.Env))
	for _, list := range [][]string{s.Env, s.Docker.Env} {
		for _, name := range list {
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			merged = append(merged, name)
		}
	}
	return merged
}

// Complete checks the settings, fills in the defaults and makes each path absolute. A relative path
// starts at directory.
func (s Settings) Complete(directory string) (Settings, error) {
	if s.ControlPlane == "" {
		s.ControlPlane = defaultControlPlane
	}
	err := checkControlPlane(s.ControlPlane)
	if err != nil {
		return Settings{}, err
	}
	if s.TokenFile == "" {
		s.TokenFile = filepath.FromSlash(defaultTokenFile)
	}
	s.TokenFile, err = strictyaml.Path(s.TokenFile, directory)
	if err != nil {
		return Settings{}, fmt.Errorf("resolve token_file: %w", err)
	}
	if s.Slots == 0 {
		s.Slots = 1
	}
	if s.Slots < 0 {
		return Settings{}, errors.New("slots must be positive")
	}
	if s.DataDirectory == "" {
		s.DataDirectory = filepath.FromSlash(defaultDataDirectory)
	}
	s.DataDirectory, err = strictyaml.Path(s.DataDirectory, directory)
	if err != nil {
		return Settings{}, fmt.Errorf("resolve data_directory: %w", err)
	}
	return s.completeSteps(directory)
}

// completeSteps has the rules for what a step can reach. Each constructor of a runner calls it again,
// because a program can fill Settings without Complete.
func (s Settings) completeSteps(directory string) (Settings, error) {
	s = s.copied()
	for _, name := range s.Env {
		if !runner.ValidEnvironmentName(name) {
			return Settings{}, fmt.Errorf("env: invalid environment variable name %q", name)
		}
	}
	if err := s.checkCredentials(directory); err != nil {
		return Settings{}, err
	}
	var err error
	if s.Labels, err = runnerv1.NormalizeLabels(s.Labels); err != nil {
		return Settings{}, fmt.Errorf("labels: %w", err)
	}
	if s.Docker != nil && s.Kubernetes != nil {
		return Settings{}, errors.New("configure only one of docker and kubernetes")
	}
	for _, program := range s.ACP {
		if err := contract.ValidateRunnerHarness(contract.ACPHarness(program)); err != nil {
			return Settings{}, fmt.Errorf("acp: %w", err)
		}
	}
	if len(s.ACP) > 0 {
		switch {
		case s.Kubernetes != nil:
			return Settings{}, fmt.Errorf("acp: a runner on %s cannot see what its steps run on, so it takes any run; remove acp", s.Kind())
		case s.Docker != nil && len(s.Docker.Harnesses) > 0:
			return Settings{}, errors.New("acp: a Docker runner with docker.harnesses offers only those and does not look in its image; name each program there as acp:<program>, or remove docker.harnesses")
		}
	}
	if s.Login.Enabled && s.Kubernetes != nil {
		return Settings{}, errors.New("login: Kubernetes runners do not support login")
	}
	if s.Login.Enabled && s.Docker != nil {
		return Settings{}, errors.New("login: Docker runners do not support login")
	}
	if len(s.StepUsers) > 0 {
		switch {
		case !s.Local():
			return Settings{}, fmt.Errorf("step_users: only a local runner starts steps as another user, and this runner is %s", s.Kind())
		case goos != "linux":
			return Settings{}, fmt.Errorf("step_users: steps run as another user only on Linux, and this host runs %s", goos)
		case s.Login.Enabled:
			return Settings{}, errors.New("step_users: a step that runs as another user cannot use this user's logins; remove login or step_users")
		}
	}
	if s.Kubernetes != nil && s.WarmWorkspaces {
		return Settings{}, errors.New("warm_workspaces: a Kubernetes runner does not support warm workspaces; remove the setting")
	}
	if slices.Contains(s.EffectiveEnv(), contract.ProxySecretEnv) {
		return Settings{}, fmt.Errorf("%s proves a request came through the proxy in front of the control plane, so a step that held it could sign in as any member; remove it from env and docker.env", contract.ProxySecretEnv)
	}
	if s.Login.Copy, err = cleanLoginCopy(s.Login.Copy); err != nil {
		return Settings{}, fmt.Errorf("login.copy: %w", err)
	}
	if len(s.Login.Copy) > 0 && !s.Sandbox.Enabled {
		return Settings{}, errors.New("login.copy: only a sandboxed run has a private home to copy into; set sandbox.enabled: true, or remove copy, since an unsandboxed login run already uses your real home")
	}
	if s.Sandbox.Enabled {
		if err := s.applySandboxDefaults(directory); err != nil {
			return Settings{}, err
		}
	}
	if s.Docker != nil {
		*s.Docker = s.Docker.WithDefaults()
		if err := s.Docker.Validate(); err != nil {
			return Settings{}, err
		}
	}
	if s.Kubernetes != nil && s.Kubernetes.Kubeconfig != "" {
		s.Kubernetes.Kubeconfig, err = strictyaml.Path(s.Kubernetes.Kubeconfig, directory)
		if err != nil {
			return Settings{}, fmt.Errorf("resolve kubeconfig: %w", err)
		}
	}
	return s, nil
}

func (s Settings) copied() Settings {
	s.Credentials = slices.Clone(s.Credentials)
	for index := range s.Credentials {
		s.Credentials[index].Hosts = slices.Clone(s.Credentials[index].Hosts)
	}
	s.Sandbox.Read, s.Sandbox.Write = slices.Clone(s.Sandbox.Read), slices.Clone(s.Sandbox.Write)
	s.Sandbox.Reach, s.Sandbox.Deny = slices.Clone(s.Sandbox.Reach), slices.Clone(s.Sandbox.Deny)
	s.Sandbox.Unwritable = slices.Clone(s.Sandbox.Unwritable)
	if s.Docker != nil {
		s.Docker = new(*s.Docker)
	}
	if s.Kubernetes != nil {
		s.Kubernetes = new(*s.Kubernetes)
	}
	return s
}

func cleanLoginCopy(paths []string) ([]string, error) {
	var cleaned []string
	for _, path := range paths {
		clean := filepath.Clean(path)
		if strings.TrimSpace(clean) == "" || clean == "." || !filepath.IsLocal(clean) {
			return nil, fmt.Errorf("%q must name a path below your home directory, such as .claude/skills", path)
		}
		if !slices.Contains(cleaned, clean) {
			cleaned = append(cleaned, clean)
		}
	}
	return cleaned, nil
}

func (s *Settings) applySandboxDefaults(directory string) error {
	switch {
	case s.Kubernetes != nil:
		return errors.New("sandbox: Kubernetes runners isolate steps in pods; remove the sandbox block")
	case s.Docker != nil:
		return errors.New("sandbox: Docker runners isolate steps in containers; remove the sandbox block")
	case sandboxes[goos] == "":
		return fmt.Errorf("sandbox: the sandbox needs macOS or Linux, and this host runs %s", goos)
	}
	for _, list := range []struct {
		name    string
		paths   []string
		resolve func(path, directory string) (string, error)
	}{
		{"read", s.Sandbox.Read, canonicalPath},
		{"write", s.Sandbox.Write, canonicalPath},
		// The sandbox needs the links in these paths, because a step could change one.
		{"deny", s.Sandbox.Deny, absolutePath},
	} {
		for index, path := range list.paths {
			resolved, err := list.resolve(path, directory)
			if err != nil {
				return fmt.Errorf("sandbox.%s: %w", list.name, err)
			}
			list.paths[index] = resolved
		}
	}
	return s.checkReach()
}

func (s *Settings) checkReach() error {
	reach, err := egress.CheckReach(s.Sandbox.Reach, s.controlPlaneAddress())
	if err != nil {
		return fmt.Errorf("%s: %w", reachSetting, err)
	}
	s.Sandbox.Reach = reach
	return nil
}

// canonicalPath names the file the sandbox sees: /tmp is /private/tmp on macOS.
func canonicalPath(path, directory string) (string, error) {
	absolute, err := absolutePath(path, directory)
	if err != nil {
		return "", err
	}
	resolved, _, err := sandbox.Follow(absolute)
	if err != nil {
		return "", fmt.Errorf("resolve %q: %w", path, err)
	}
	return resolved, nil
}

func absolutePath(path, directory string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("a path is empty")
	}
	return strictyaml.Path(path, directory)
}

func (s *Settings) checkCredentials(directory string) error {
	seen := map[string]bool{}
	for index := range s.Credentials {
		credential := &s.Credentials[index]
		name := credential.Name
		switch {
		case !runner.ValidEnvironmentName(name):
			return fmt.Errorf("credentials: invalid environment variable name %q", name)
		case seen[name]:
			return fmt.Errorf("credentials: %s is listed twice", name)
		case slices.Contains(s.EffectiveEnv(), name):
			return fmt.Errorf("credentials: %s is in env too, which gives every step its value; remove it from env", name)
		case name == forge.GitHubTokenEnv || name == "GITHUB_TOKEN" || strings.HasPrefix(name, "TSUNE_"):
			return fmt.Errorf("credentials: Tsune sets %s itself; the forge token already stays with the runner, so remove it", name)
		case s.Kubernetes != nil && credential.File != "":
			return fmt.Errorf("credentials: %s: a Kubernetes runner reads it from the key %s of the Secret %s; remove file", name, name, s.Kubernetes.Secret)
		case len(credential.Hosts) == 0:
			return fmt.Errorf("credentials: %s needs hosts, the hosts that may receive it, such as [api.anthropic.com]", name)
		}
		seen[name] = true
		for position, host := range credential.Hosts {
			host = strings.ToLower(strings.TrimSpace(host))
			if !forge.ValidHost(host) {
				return fmt.Errorf("credentials: %s: %q is not a host name; a wildcard or a URL does not work here", name, host)
			}
			if s.Kubernetes != nil && strings.Contains(host, ":") {
				return fmt.Errorf("credentials: %s: %q: the cluster's egress proxy reaches only port 443; remove the port", name, host)
			}
			credential.Hosts[position] = host
		}
		if credential.File != "" {
			path, err := strictyaml.Path(credential.File, directory)
			if err != nil {
				return fmt.Errorf("credentials: %s: %w", name, err)
			}
			credential.File = path
		}
	}
	return nil
}

func (s Settings) CheckCredentials() error {
	var failed []error
	for _, credential := range s.Credentials {
		if _, err := credential.Value(); err != nil {
			failed = append(failed, fmt.Errorf("credentials: %w", err))
		}
	}
	return errors.Join(failed...)
}

func readToken(path string) (string, error) {
	body, err := readTokenFile(path)
	if err != nil {
		return "", fmt.Errorf("read token file %q: %w", path, err)
	}
	token := strings.TrimSpace(string(body))
	if token == "" {
		return "", fmt.Errorf("token file %q is empty", path)
	}
	return token, nil
}

func readTokenFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, maxTokenBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxTokenBytes {
		return nil, fmt.Errorf("file exceeds %d bytes", maxTokenBytes)
	}
	return body, nil
}

func (s Settings) controlPlaneAddress() string {
	parsed, err := url.Parse(s.ControlPlane)
	if err != nil || parsed.Host == "" {
		return ""
	}
	port := parsed.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[parsed.Scheme]
	}
	return net.JoinHostPort(strings.ToLower(parsed.Hostname()), port)
}

func checkControlPlane(text string) error {
	parsed, err := url.Parse(text)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return errors.New("control_plane must be an http or https URL with no user name or password")
	}
	return nil
}
