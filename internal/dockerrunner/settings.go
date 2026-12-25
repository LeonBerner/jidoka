package dockerrunner

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/runner"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

const (
	defaultDockerMemory    = "4g"
	defaultDockerCPUs      = 2.0
	defaultDockerPIDsLimit = 512
)

var (
	dockerImagePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]*$`)
	dockerNamePattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	dockerMemoryPattern = regexp.MustCompile(`^[1-9][0-9]*([bkmgBKMG][bB]?)?$`)
	allowedHostPattern  = regexp.MustCompile(`^(\*\.)?[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)
)

type Settings struct {
	Image   string `yaml:"image"`
	Runtime string `yaml:"runtime"`
	Network string `yaml:"network"`
	// AllowedHosts, when set, are the only hosts the runner's egress proxy lets
	// a container reach, besides its forge's and its credentials'.
	AllowedHosts []string `yaml:"allowed_hosts"`
	Memory       string   `yaml:"memory"`
	CPUs         float64  `yaml:"cpus"`
	PIDsLimit    int      `yaml:"pids_limit"`
	Env          []string `yaml:"env"`
	Harnesses    []string `yaml:"harnesses"`
}

func (s Settings) WithDefaults() Settings {
	s.applyDefaults()
	return s
}

func (s *Settings) applyDefaults() {
	s.Image = strings.TrimSpace(s.Image)
	s.Runtime = strings.TrimSpace(s.Runtime)
	s.Network = strings.TrimSpace(s.Network)
	s.Memory = strings.TrimSpace(s.Memory)
	if s.Memory == "" {
		s.Memory = defaultDockerMemory
	}
	if s.CPUs == 0 {
		s.CPUs = defaultDockerCPUs
	}
	if s.PIDsLimit == 0 {
		s.PIDsLimit = defaultDockerPIDsLimit
	}
	if len(s.Harnesses) > 0 {
		seen := make(map[string]struct{}, len(s.Harnesses))
		unique := make([]string, 0, len(s.Harnesses))
		for _, name := range s.Harnesses {
			name = strings.TrimSpace(name)
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			unique = append(unique, name)
		}
		slices.Sort(unique)
		s.Harnesses = unique
	}
}

func (s Settings) Validate() error {
	if s.Image == "" {
		return errors.New("docker: image is required")
	}
	if !dockerImagePattern.MatchString(s.Image) {
		return fmt.Errorf("docker: invalid image %q", s.Image)
	}
	if s.Runtime != "" && !dockerNamePattern.MatchString(s.Runtime) {
		return fmt.Errorf("docker: invalid runtime %q", s.Runtime)
	}
	if s.Network != "" && !dockerNamePattern.MatchString(s.Network) {
		return fmt.Errorf("docker: invalid network %q", s.Network)
	}
	for _, host := range s.AllowedHosts {
		if !allowedHostPattern.MatchString(host) {
			return fmt.Errorf("docker: allowed_hosts entry %q is not a host name", host)
		}
	}
	if s.Memory == "" || !dockerMemoryPattern.MatchString(s.Memory) {
		return fmt.Errorf("docker: invalid memory limit %q (expected e.g. 4g or 512m)", s.Memory)
	}
	if math.IsNaN(s.CPUs) || math.IsInf(s.CPUs, 0) || s.CPUs <= 0 {
		return errors.New("docker: cpus must be positive")
	}
	if s.PIDsLimit <= 0 {
		return errors.New("docker: pids_limit must be positive")
	}
	for _, name := range s.Env {
		if !runner.ValidEnvironmentName(name) {
			return fmt.Errorf("docker.env: invalid environment variable name %q", name)
		}
	}
	for _, name := range s.Harnesses {
		if err := contract.ValidateRunnerHarness(name); err != nil {
			return fmt.Errorf("docker.harnesses: %w", err)
		}
	}
	return nil
}
