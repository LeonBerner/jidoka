package controlplane

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
)

type Role int

const (
	RoleAll Role = iota
	RoleAPI
	RoleScheduler
	RoleFanout
)

var roleNames = []string{RoleAll: "all", RoleAPI: "api", RoleScheduler: "scheduler", RoleFanout: "fanout"}

func Roles() string { return strings.Join(roleNames, "|") }

func ParseRole(name string) (Role, error) {
	if i := slices.Index(roleNames, name); i >= 0 {
		return Role(i), nil
	}
	return 0, fmt.Errorf("unknown role %q: want one of %s", name, Roles())
}

func (r Role) String() string { return roleNames[r] }

func (r Role) schedules() bool { return r == RoleAll || r == RoleScheduler }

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
