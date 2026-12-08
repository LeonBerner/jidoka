package controlplane

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// Role is the part of the control plane a process runs. One process runs all of
// it by default. On PostgreSQL, the same binary can run each part as processes
// of its own, which scale apart: the changes channel tells every process what
// the others commit.
type Role int

const (
	// RoleAll serves the API and the streams and runs the scheduler.
	RoleAll Role = iota
	// RoleAPI serves the API, the streams, MCP, the runner protocol and the web app.
	RoleAPI
	// RoleScheduler runs the work of the leader: the job workflows, the outbox,
	// the schedules, the pollers and the pruning. It serves only /healthz.
	RoleScheduler
	// RoleFanout serves only the streams that watch jobs, and /healthz.
	RoleFanout
)

var roleNames = []string{RoleAll: "all", RoleAPI: "api", RoleScheduler: "scheduler", RoleFanout: "fanout"}

// Roles names every role, for a flag's help.
func Roles() string { return strings.Join(roleNames, "|") }

// ParseRole reads a role by its name.
func ParseRole(name string) (Role, error) {
	if i := slices.Index(roleNames, name); i >= 0 {
		return Role(i), nil
	}
	return 0, fmt.Errorf("unknown role %q: want one of %s", name, Roles())
}

func (r Role) String() string { return roleNames[r] }

// schedules says whether the process runs the leader's work, once it holds
// the lease.
func (r Role) schedules() bool { return r == RoleAll || r == RoleScheduler }

// serves says whether the process answers a method of the contract.
func (r Role) serves(method protoreflect.MethodDescriptor) bool {
	switch r {
	case RoleAll, RoleAPI:
		return true
	case RoleFanout:
		return method.IsStreamingServer()
	default:
		return false
	}
}
