package config

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/LeonBerner/jidoka/internal/harness"
)

const defaultRexProgram = "jidoka"

var rexHostName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

type Rex struct {
	Hosts     []RexHost `yaml:"hosts"`
	Harnesses []string  `yaml:"harnesses"`
}

type RexHost struct {
	Name string `yaml:"name"`
	// Server is what rex -S takes.
	Server string `yaml:"server"`
	Slots  int    `yaml:"slots"`
	// Config and Program are paths on the host.
	Config  string `yaml:"config"`
	Program string `yaml:"jidoka"`
}

func (r *Rex) applyDefaults() error {
	if len(r.Hosts) == 0 {
		return errors.New("rex.hosts: name at least one Rex server")
	}
	named := map[string]bool{}
	for index := range r.Hosts {
		host := &r.Hosts[index]
		if !rexHostName.MatchString(host.Name) {
			return fmt.Errorf("rex.hosts: the name %q must match %s", host.Name, rexHostName)
		}
		if named[host.Name] {
			return fmt.Errorf("rex.hosts: two hosts have the name %s", host.Name)
		}
		named[host.Name] = true
		if host.Server == "" || strings.HasPrefix(host.Server, "-") {
			return fmt.Errorf("rex.hosts: %s needs server, such as ssh://me@studio", host.Name)
		}
		if !path.IsAbs(host.Config) {
			return fmt.Errorf("rex.hosts: %s needs config, the absolute path of the runner.yaml on that host", host.Name)
		}
		if host.Program == "" {
			host.Program = defaultRexProgram
		}
		if strings.HasPrefix(host.Program, "-") {
			return fmt.Errorf("rex.hosts: %s has a jidoka that is not a program: %q", host.Name, host.Program)
		}
		if host.Slots == 0 {
			host.Slots = 1
		}
		if host.Slots < 0 {
			return fmt.Errorf("rex.hosts: the slots of %s must be positive", host.Name)
		}
	}
	for _, name := range r.Harnesses {
		if err := harness.ValidateRunnerHarness(name); err != nil {
			return fmt.Errorf("rex.harnesses: %w", err)
		}
	}
	return nil
}

func (r Rex) slots() int {
	total := 0
	for _, host := range r.Hosts {
		total += host.Slots
	}
	return total
}

// checkRex refuses each setting that belongs to the runner.yaml of a host.
func (r Runner) checkRex() error {
	for _, setting := range []struct {
		name string
		set  bool
	}{
		{"docker", r.Docker != nil}, {"kubernetes", r.Kubernetes != nil}, {"sandbox", r.Sandbox.Enabled},
		{"login", r.Login.Enabled}, {"env", len(r.Env) > 0}, {"credentials", len(r.Credentials) > 0},
		{"acp", len(r.ACP) > 0}, {"step_users", len(r.StepUsers) > 0}, {"warm_workspaces", r.WarmWorkspaces},
	} {
		if setting.set {
			return fmt.Errorf("rex: the steps run on the hosts, so set %s in the runner.yaml of each host and remove it here", setting.name)
		}
	}
	if r.Slots != 0 {
		return errors.New("rex: set slots for each host in rex.hosts, and remove slots here")
	}
	return nil
}
