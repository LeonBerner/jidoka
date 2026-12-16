package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

const (
	defaultE2BAPIURL     = "https://api.e2b.app"
	defaultE2BSandboxURL = "https://sandbox.e2b.app"
)

var (
	e2bTemplatePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:-]*$`)
	allowedHostPattern = regexp.MustCompile(`^(\*\.)?[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)
)

// E2B is operator-owned configuration for running each run in its own E2B
// sandbox, a Firecracker microVM that E2B hosts.
type E2B struct {
	// Template names the E2B template each sandbox starts from. It must have
	// jidoka on PATH.
	Template string `yaml:"template"`
	// APIURL is E2B's control API, and SandboxURL the proxy in front of each
	// sandbox's envd.
	APIURL     string `yaml:"api_url"`
	SandboxURL string `yaml:"sandbox_url"`
	// AllowedHosts, when set, are the only hosts a sandbox may reach.
	AllowedHosts []string `yaml:"allowed_hosts"`
}

// WithDefaults returns a copy of e with E2B's own URLs where none are set.
func (e E2B) WithDefaults() E2B {
	e.Template = strings.TrimSpace(e.Template)
	e.APIURL = strings.TrimSuffix(strings.TrimSpace(e.APIURL), "/")
	e.SandboxURL = strings.TrimSuffix(strings.TrimSpace(e.SandboxURL), "/")
	if e.APIURL == "" {
		e.APIURL = defaultE2BAPIURL
	}
	if e.SandboxURL == "" {
		e.SandboxURL = defaultE2BSandboxURL
	}
	return e
}

// Validate checks the template, that both URLs are https, or http only on
// this machine, and that every allowed host is a host name.
func (e E2B) Validate() error {
	if e.Template == "" {
		return errors.New("e2b: template is required")
	}
	if !e2bTemplatePattern.MatchString(e.Template) {
		return fmt.Errorf("e2b: invalid template %q", e.Template)
	}
	for _, address := range []struct{ key, value string }{{"api_url", e.APIURL}, {"sandbox_url", e.SandboxURL}} {
		if !secureURL(address.value) {
			return fmt.Errorf("e2b: %s %q must be an https URL, or http on this machine", address.key, address.value)
		}
	}
	for _, host := range e.AllowedHosts {
		if !allowedHostPattern.MatchString(host) {
			return fmt.Errorf("e2b: allowed_hosts entry %q is not a host name", host)
		}
	}
	return nil
}

// secureURL reports whether raw is an https URL, or an http URL on a loopback
// host, which tests use.
func secureURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return false
	}
	switch parsed.Scheme {
	case "https":
		return true
	case "http":
		ip := net.ParseIP(parsed.Hostname())
		return parsed.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	}
	return false
}
