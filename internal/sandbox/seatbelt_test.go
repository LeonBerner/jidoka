package sandbox

import (
	"slices"
	"strings"
	"testing"
)

func TestSeatbeltPassesEveryPathAsAParameter(t *testing.T) {
	policy := Policy{Read: []string{"/r0", "/r1"}, Write: []string{"/w0"}, Deny: []string{"/d0"}, Tag: "jidoka-tag"}
	args := seatbeltCommand(SandboxExec, policy, []string{"/bin/sh", "-e", "-c", "echo hi"})
	if args[0] != SandboxExec || args[1] != "-p" {
		t.Fatalf("args = %q", args)
	}
	want := []string{"-D", "TAG=jidoka-tag", "-D", "READ_0=/r0", "-D", "READ_1=/r1", "-D", "WRITE_0=/w0", "-D", "DENY_0=/d0", "--", "/bin/sh", "-e", "-c", "echo hi"}
	if !slices.Equal(args[3:], want) {
		t.Fatalf("args after the profile = %q, want %q", args[3:], want)
	}
	profile := args[2]
	for _, rule := range []string{
		"(allow file-read*\n  (subpath (param \"READ_0\"))\n  (subpath (param \"READ_1\")))",
		"(allow file-read* file-write* network-outbound network-bind\n  (subpath (param \"WRITE_0\")))",
		"(deny file-read* file-write* network-outbound\n  (subpath (param \"DENY_0\"))\n  (with message (param \"TAG\")))",
	} {
		if !strings.Contains(profile, rule) {
			t.Fatalf("profile lacks %q:\n%s", rule, profile)
		}
	}
	if !strings.HasSuffix(profile, "(with message (param \"TAG\")))\n") {
		t.Fatal("the denials must be the last rules, so they win")
	}
}

func TestHostilePathsCannotChangeTheProfile(t *testing.T) {
	plain := seatbeltCommand(SandboxExec, Policy{Read: []string{"/a"}, Write: []string{"/b"}, Deny: []string{"/c"}}, []string{"true"})
	for _, path := range hostilePaths {
		args := seatbeltCommand(SandboxExec, Policy{Read: []string{path}, Write: []string{path}, Deny: []string{path}}, []string{"true"})
		if args[2] != plain[2] {
			t.Fatalf("path %q changed the profile:\n%s", path, args[2])
		}
		for _, param := range []string{"READ_0=", "WRITE_0=", "DENY_0="} {
			if !slices.Contains(args, param+path) {
				t.Fatalf("path %q is not passed whole as %s: %q", path, param, args)
			}
		}
	}
}

func TestEmptyListsAddNoRule(t *testing.T) {
	profile := seatbeltCommand(SandboxExec, Policy{}, []string{"true"})[2]
	if profile != baseProfile {
		t.Fatalf("an empty policy changed the base profile:\n%s", profile)
	}
	for _, rule := range []string{"(allow default)", "(allow file-read*)", "(allow file-write*"} {
		if strings.Contains(profile, rule) {
			t.Fatalf("profile allows too much with %q", rule)
		}
	}
	if !strings.Contains(profile, "(deny default (with message (param \"TAG\")))") {
		t.Fatal("the profile must deny by default")
	}
}
