package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/harness"
	"go.yaml.in/yaml/v3"
)

const (
	defaultRunnerData  = StateDir + "/runner"
	defaultRunnerToken = StateDir + "/runner.token"
)

// goos is the host's operating system. Tests replace it.
var goos = runtime.GOOS

// sandboxes names the sandbox that confines a local runner's steps on each
// operating system that has one.
var sandboxes = map[string]string{"darwin": "seatbelt", "linux": "bubblewrap"}

var (
	environmentName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	runnerLabelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
)

// NormalizeLabels trims, lowercases, validates, deduplicates, and sorts runner
// or runs_on labels. Empty input returns nil.
func NormalizeLabels(labels []string) ([]string, error) {
	if len(labels) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(labels))
	normalized := make([]string, 0, len(labels))
	for _, raw := range labels {
		label := strings.ToLower(strings.TrimSpace(raw))
		if !runnerLabelPattern.MatchString(label) {
			return nil, fmt.Errorf("invalid label %q: must start with a letter or digit and contain only letters, digits, dots, hyphens and underscores", raw)
		}
		if _, ok := seen[label]; ok {
			continue
		}
		seen[label] = struct{}{}
		normalized = append(normalized, label)
	}
	slices.Sort(normalized)
	return normalized, nil
}

// Runner is the configuration of one machine or cluster that runs steps.
type Runner struct {
	Kubernetes *Kubernetes `yaml:"kubernetes"`
	Docker     *Docker     `yaml:"docker"`
	E2B        *E2B        `yaml:"e2b"`
	// Env names the variables passed from the runner's own environment to
	// every step, such as ANTHROPIC_API_KEY or LINEAR_API_KEY.
	Env []string `yaml:"env"`
	// Credentials are the secrets the runner keeps from its steps. A step gets
	// a placeholder for each, and the runner's egress proxy puts in the value.
	Credentials []Credential `yaml:"credentials"`
	// Labels are optional host tags this runner advertises (e.g. macos, gpu, vpc)
	// so pipelines and jobs can target specific hosts with runs_on.
	Labels []string `yaml:"labels"`
	// ACP names the programs that speak the Agent Client Protocol this
	// runner offers, by the name it finds on PATH. A local runner offers
	// acp:<program> for each it finds there, and a Docker runner for each its
	// image has, so it takes the acp agents that run them.
	ACP []string `yaml:"acp"`
	// Sandbox confines every step of a local runner to its own run.
	Sandbox Sandbox `yaml:"sandbox"`
	// Login lets steps use the logins on this machine. See Login.
	Login Login `yaml:"login"`
	// WarmWorkspaces keeps each project's warm workspace, in the data
	// directory, as an image for a cluster or as an E2B snapshot, so its runs
	// start from a copy. It is off by default for the storage it takes.
	WarmWorkspaces bool `yaml:"warm_workspaces"`
	// StepUsers are the OS users a local runner starts steps as, one for each
	// run going at once, with the git it runs on a run's workspace. Empty is
	// the runner's own user for every run.
	StepUsers     []string `yaml:"step_users"`
	ControlPlane  string   `yaml:"control_plane"`
	TokenFile     string   `yaml:"token_file"`
	DataDirectory string   `yaml:"data_directory"`
	Slots         int      `yaml:"slots"`
	configDir     string
}

// Login lets steps use the logins on this machine. Without the sandbox a step
// gets the user's real home, as it can read it anyway. With the sandbox, which
// hides the real home, the runner seeds each run's private home with the
// harness logins before the first step, and nothing is copied back. In YAML it
// is `login: true` or, with the sandbox, a block that lists paths to copy as
// well: `login: {copy: [.claude/skills]}`.
type Login struct {
	Enabled bool
	// Copy lists paths below the user's home, such as .claude/skills, that
	// are copied into a sandboxed run's home next to the login files every
	// harness needs. Nothing else is copied. It is an error without the sandbox.
	Copy []string
}

func (l *Login) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return node.Decode(&l.Enabled)
	}
	var unknown []string
	for index := 0; index+1 < len(node.Content); index += 2 {
		if key := node.Content[index]; key.Value != "copy" {
			unknown = append(unknown, fmt.Sprintf("line %d: field %s not found in type config.Login", key.Line, key.Value))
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

// Sandbox runs each step of a local runner inside the host's sandbox, Seatbelt
// on macOS and bubblewrap on Linux, which lets it read the system and write
// only its own run.
type Sandbox struct {
	Enabled bool `yaml:"enabled"`
	// Read lists extra paths steps may read.
	Read []string `yaml:"read"`
	// Write lists extra paths steps may read and write.
	Write []string `yaml:"write"`
}

func LoadRunner(path string) (Runner, error) {
	if path == "" {
		defaultPath, err := defaultConfigPath("runner.yaml")
		if err != nil {
			return Runner{}, err
		}
		path = defaultPath
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return Runner{}, fmt.Errorf("resolve runner config: %w", err)
	}
	runner := Runner{}
	if err := decodeFile(absPath, &runner); err != nil {
		return Runner{}, err
	}
	runner.configDir = filepath.Dir(absPath)
	return applyRunnerDefaults(runner)
}

// Token reads the bearer token this runner presents to the control plane.
func (r Runner) Token() (string, error) { return readToken(r.TokenFile) }

// Kind says where this runner's runs happen, and what confines them.
func (r Runner) Kind() string {
	switch {
	case r.Kubernetes != nil:
		return "kubernetes"
	case r.E2B != nil:
		return "e2b"
	case r.Docker != nil && r.Docker.Runtime != "":
		return fmt.Sprintf("docker (%s)", r.Docker.Runtime)
	case r.Docker != nil:
		return "docker"
	case r.Sandbox.Enabled:
		return "local (" + sandboxes[goos] + ")"
	}
	return "local"
}

// Isolation is how strongly this runner keeps a run from its host, which
// decides the pipelines it may take. A Kubernetes runner's Job always runs
// under gVisor, and an E2B sandbox is a Firecracker microVM.
func (r Runner) Isolation() runnerv1.Isolation {
	switch {
	case r.Kubernetes != nil:
		return runnerv1.IsolationGVisor
	case r.E2B != nil:
		return runnerv1.IsolationMicroVM
	case r.Docker != nil && r.Docker.Runtime == "runsc":
		return runnerv1.IsolationGVisor
	case r.Docker != nil:
		return runnerv1.IsolationContainer
	case r.Sandbox.Enabled:
		return runnerv1.IsolationProcess
	}
	return runnerv1.IsolationNone
}

// Local reports whether this runner runs steps as processes on this machine.
func (r Runner) Local() bool { return r.Kubernetes == nil && r.Docker == nil && r.E2B == nil }

// Harnesses lists what this runner runs: a pipeline's steps.
func (r Runner) Harnesses() []string { return []string{"steps"} }

// EffectiveEnv returns the deduplicated list of environment variable names
// forwarded from the runner host to steps, combining top-level env and
// docker.env when configured.
func (r Runner) EffectiveEnv() []string {
	if r.Docker == nil || len(r.Docker.Env) == 0 {
		return append([]string(nil), r.Env...)
	}
	seen := make(map[string]struct{}, len(r.Env)+len(r.Docker.Env))
	merged := make([]string, 0, len(r.Env)+len(r.Docker.Env))
	for _, list := range [][]string{r.Env, r.Docker.Env} {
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

func applyRunnerDefaults(runner Runner) (Runner, error) {
	address, err := url.Parse(runner.ControlPlane)
	if err != nil || (address.Scheme != "http" && address.Scheme != "https") || address.Host == "" {
		return Runner{}, errors.New("control_plane must be an http or https URL")
	}
	if runner.TokenFile == "" {
		runner.TokenFile = filepath.FromSlash(defaultRunnerToken)
	}
	runner.TokenFile, err = resolveConfigPath(runner.TokenFile, runner.configDir)
	if err != nil {
		return Runner{}, fmt.Errorf("resolve token_file: %w", err)
	}
	if runner.Slots == 0 {
		runner.Slots = 1
	}
	if runner.Slots < 0 {
		return Runner{}, errors.New("slots must be positive")
	}
	if runner.DataDirectory == "" {
		runner.DataDirectory = filepath.FromSlash(defaultRunnerData)
	}
	runner.DataDirectory, err = resolveConfigPath(runner.DataDirectory, runner.configDir)
	if err != nil {
		return Runner{}, fmt.Errorf("resolve data_directory: %w", err)
	}
	for _, name := range runner.Env {
		if !environmentName.MatchString(name) {
			return Runner{}, fmt.Errorf("env: invalid environment variable name %q", name)
		}
	}
	if err := runner.checkCredentials(); err != nil {
		return Runner{}, err
	}
	runner.Labels, err = NormalizeLabels(runner.Labels)
	if err != nil {
		return Runner{}, fmt.Errorf("labels: %w", err)
	}
	elsewhere := 0
	for _, configured := range []bool{runner.Docker != nil, runner.Kubernetes != nil, runner.E2B != nil} {
		if configured {
			elsewhere++
		}
	}
	if elsewhere > 1 {
		return Runner{}, errors.New("configure only one of docker, kubernetes and e2b")
	}
	for _, program := range runner.ACP {
		if err := harness.ValidateRunnerHarness(harness.ACPHarness(program)); err != nil {
			return Runner{}, fmt.Errorf("acp: %w", err)
		}
	}
	if len(runner.ACP) > 0 {
		switch {
		case runner.Kubernetes != nil, runner.E2B != nil:
			return Runner{}, fmt.Errorf("acp: a runner on %s cannot see what its steps run on, so it takes any run; remove acp", runner.Kind())
		case runner.Docker != nil && len(runner.Docker.Harnesses) > 0:
			return Runner{}, errors.New("acp: a Docker runner with docker.harnesses offers only those and does not look in its image; name each program there as acp:<program>, or remove docker.harnesses")
		}
	}
	if runner.Login.Enabled && runner.Kubernetes != nil {
		return Runner{}, errors.New("login: Kubernetes runners do not support login")
	}
	if runner.Login.Enabled && runner.Docker != nil {
		return Runner{}, errors.New("login: Docker runners do not support login")
	}
	if runner.Login.Enabled && runner.E2B != nil {
		return Runner{}, errors.New("login: E2B runners do not support login")
	}
	if len(runner.StepUsers) > 0 {
		switch {
		case !runner.Local():
			return Runner{}, fmt.Errorf("step_users: only a local runner starts steps as another user, and this runner is %s", runner.Kind())
		case goos != "linux":
			return Runner{}, fmt.Errorf("step_users: steps run as another user only on Linux, and this host runs %s", goos)
		case runner.Login.Enabled:
			return Runner{}, errors.New("step_users: a step that runs as another user cannot use this user's logins; remove login or step_users")
		}
	}
	if runner.Kubernetes != nil && runner.WarmWorkspaces != (runner.Kubernetes.WarmRepository != "") {
		return Runner{}, errors.New("warm_workspaces: a Kubernetes runner keeps warm workspaces as images; set both warm_workspaces: true and kubernetes.warm_repository, or neither")
	}
	if runner.E2B != nil && slices.Contains(runner.Env, E2BAPIKeyEnv) {
		return Runner{}, fmt.Errorf("env: %s stays with the runner and never reaches a step; remove it from env", E2BAPIKeyEnv)
	}
	if slices.Contains(runner.EffectiveEnv(), ProxySecretEnv) {
		return Runner{}, fmt.Errorf("%s proves a request came through the proxy in front of the control plane, so a step that held it could sign in as any member; remove it from env and docker.env", ProxySecretEnv)
	}
	if runner.Login.Copy, err = cleanLoginCopy(runner.Login.Copy); err != nil {
		return Runner{}, fmt.Errorf("login.copy: %w", err)
	}
	if len(runner.Login.Copy) > 0 && !runner.Sandbox.Enabled {
		return Runner{}, errors.New("login.copy: only a sandboxed run has a private home to copy into; set sandbox.enabled: true, or remove copy, since an unsandboxed login run already uses your real home")
	}
	if runner.Sandbox.Enabled {
		if err := runner.applySandboxDefaults(); err != nil {
			return Runner{}, err
		}
	}
	if runner.Docker != nil {
		runner.Docker.applyDefaults()
		if err := runner.Docker.Validate(); err != nil {
			return Runner{}, err
		}
	}
	if runner.E2B != nil {
		*runner.E2B = runner.E2B.WithDefaults()
		if err := runner.E2B.Validate(); err != nil {
			return Runner{}, err
		}
	}
	if runner.Kubernetes != nil && runner.Kubernetes.Kubeconfig != "" {
		runner.Kubernetes.Kubeconfig, err = resolveConfigPath(runner.Kubernetes.Kubeconfig, runner.configDir)
		if err != nil {
			return Runner{}, fmt.Errorf("resolve kubeconfig: %w", err)
		}
	}
	return runner, nil
}

// cleanLoginCopy checks that every path stays below the user's home and
// returns them cleaned, without repeats.
func cleanLoginCopy(paths []string) ([]string, error) {
	var cleaned []string
	for _, path := range paths {
		clean := filepath.Clean(path)
		if strings.TrimSpace(path) == "" || clean == "." || !filepath.IsLocal(clean) {
			return nil, fmt.Errorf("%q must name a path below your home directory, such as .claude/skills", path)
		}
		if !slices.Contains(cleaned, clean) {
			cleaned = append(cleaned, clean)
		}
	}
	return cleaned, nil
}

func (r *Runner) applySandboxDefaults() error {
	switch {
	case r.Kubernetes != nil:
		return errors.New("sandbox: Kubernetes runners isolate steps in pods; remove the sandbox block")
	case r.Docker != nil:
		return errors.New("sandbox: Docker runners isolate steps in containers; remove the sandbox block")
	case r.E2B != nil:
		return errors.New("sandbox: E2B runners isolate steps in microVMs; remove the sandbox block")
	case sandboxes[goos] == "":
		return fmt.Errorf("sandbox: the sandbox needs macOS or Linux, and this host runs %s", goos)
	}
	for _, list := range []struct {
		name  string
		paths []string
	}{{"read", r.Sandbox.Read}, {"write", r.Sandbox.Write}} {
		for index, path := range list.paths {
			canonical, err := r.canonicalPath(path)
			if err != nil {
				return fmt.Errorf("sandbox.%s: %w", list.name, err)
			}
			list.paths[index] = canonical
		}
	}
	return nil
}

// canonicalPath expands ~, makes path absolute and resolves its symlinks, so
// it names the file the sandbox sees: /tmp is /private/tmp on macOS. A path that
// does not exist yet keeps its missing tail under its canonical parent.
func (r *Runner) canonicalPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("a path is empty")
	}
	absolute, err := resolveConfigPath(path, r.configDir)
	if err != nil {
		return "", err
	}
	existing, missing := absolute, ""
	for {
		resolved, err := filepath.EvalSymlinks(existing)
		if err == nil {
			return filepath.Join(resolved, missing), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("resolve %q: %w", path, err)
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return "", fmt.Errorf("resolve %q: %w", path, err)
		}
		missing = filepath.Join(filepath.Base(existing), missing)
		existing = parent
	}
}
