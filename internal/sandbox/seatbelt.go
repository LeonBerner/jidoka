package sandbox

import (
	_ "embed"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// SandboxExec is Apple's sandbox launcher. It is always called by absolute
// path, so a PATH entry cannot stand in for it.
const SandboxExec = "/usr/bin/sandbox-exec"

//go:embed seatbelt.sbpl
var baseProfile string

//go:embed mktemp.sh
var mktempShim []byte

// seatbelt enforces a Policy on macOS with a Seatbelt profile that denies by
// default and takes every path as a parameter.
var seatbelt = backend{
	launcher:    seatbeltLauncher,
	systemPaths: seatbeltSystemPaths,
	hostEngines: []string{"/private/var/run/docker.sock", "/private/var/run/podman"},
	shims:       map[string][]byte{"mktemp": mktempShim},
	environment: func(temporary string) map[string]string {
		// The xcrun behind /usr/bin/git caches tool paths in this file.
		return map[string]string{"xcrun_db": filepath.Join(temporary, "xcrun_db")}
	},
	wrap:  seatbeltCommand,
	watch: watchUnifiedLog,
}

// seatbeltSystemPaths are the system locations every step may read, with
// the active developer directory.
func seatbeltSystemPaths() []string {
	paths := []string{
		"/bin", "/sbin", "/usr", "/System", "/Library", "/opt",
		"/private/etc", "/private/var/db", "/dev",
		// /bin/sh reads which shell to run from /private/var/select/sh.
		"/private/var/select",
		// /etc/resolv.conf links here, for resolvers that read it.
		"/private/var/run/resolv.conf",
	}
	if developer := developerDirectory(); developer != "" {
		paths = append(paths, developer)
	}
	return paths
}

// seatbeltCommand runs command under launcher with the policy's profile. The
// paths reach Seatbelt only as -D parameters, so no path can change the
// profile.
func seatbeltCommand(launcher string, p Policy, command []string) []string {
	args := []string{launcher, "-p", p.profile(), "-D", "TAG=" + p.Tag}
	for _, list := range p.lists() {
		for index, path := range list.paths {
			args = append(args, "-D", fmt.Sprintf("%s_%d=%s", list.param, index, path))
		}
	}
	args = append(args, "--")
	return append(args, command...)
}

type pathList struct {
	param string
	rule  string
	paths []string
	// filter matches each path: subpath for it and everything below it,
	// literal for it alone.
	filter string
	// modifier follows the rule's paths.
	modifier string
}

// lists are the profile's parameterised rules, in order. Seatbelt applies the
// last rule that matches, so the denials come last and win.
func (p Policy) lists() []pathList {
	return []pathList{
		{"READ", "allow file-read*", p.Read, "subpath", ""},
		{"WRITE", "allow file-read* file-write* network-outbound network-bind", p.Write, "subpath", ""},
		{"READONLY", "deny file-write*", p.ReadOnly, "subpath", `(with message (param "TAG"))`},
		{"PINNED", "deny file-write-unlink", p.Pinned, "literal", `(with message (param "TAG"))`},
		{"DENY", "deny file-read* file-write* network-outbound", p.Deny, "subpath", `(with message (param "TAG"))`},
	}
}

// profile is the base profile and one rule per list. The text depends only on
// how many paths each list has, never on what they are.
func (p Policy) profile() string {
	var profile strings.Builder
	profile.WriteString(baseProfile)
	for _, list := range p.lists() {
		// A rule without filters would match every path.
		if len(list.paths) == 0 {
			continue
		}
		fmt.Fprintf(&profile, "\n(%s", list.rule)
		for index := range list.paths {
			fmt.Fprintf(&profile, "\n  (%s (param \"%s_%d\"))", list.filter, list.param, index)
		}
		if list.modifier != "" {
			profile.WriteString("\n  " + list.modifier)
		}
		profile.WriteString(")\n")
	}
	return profile.String()
}

// seatbeltLauncher applies a trivial profile. It fails when this process
// cannot sandbox its children, as inside another sandbox: Seatbelt profiles
// do not nest.
func seatbeltLauncher() (string, error) {
	output, err := exec.Command(SandboxExec, "-p", "(version 1)(allow default)", "--", "/usr/bin/true").CombinedOutput()
	if err == nil {
		return SandboxExec, nil
	}
	reason := strings.TrimSpace(string(output))
	if reason == "" {
		reason = err.Error()
	}
	return "", fmt.Errorf("sandbox: %s cannot apply a profile (%s). Seatbelt sandboxes do not nest, so a runner inside one cannot sandbox its steps; start the runner outside any sandbox, or set sandbox.enabled: false in runner.yaml", SandboxExec, reason)
}

// developerDirectory is the active Xcode or Command Line Tools directory,
// which /usr/bin/git and the other xcrun shims run from. Xcode loads
// frameworks from elsewhere in its bundle, so for Xcode it is the whole app.
func developerDirectory() string {
	output, err := exec.Command("/usr/bin/xcode-select", "--print-path").Output()
	if err != nil {
		return ""
	}
	directory, err := filepath.EvalSymlinks(strings.TrimSpace(string(output)))
	if err != nil {
		return ""
	}
	if app, ok := strings.CutSuffix(directory, ".app/Contents/Developer"); ok {
		return app + ".app"
	}
	return directory
}
