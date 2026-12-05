// Package sandbox confines the steps a local runner starts, so a step can
// read the system and write only its own run.
package sandbox

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Executable is Apple's sandbox launcher. It is always called by absolute
// path, so a PATH entry cannot stand in for it.
const Executable = "/usr/bin/sandbox-exec"

//go:embed seatbelt.sbpl
var baseProfile string

//go:embed mktemp.sh
var mktempShim []byte

// systemPaths are the system locations every step may read.
var systemPaths = []string{
	"/bin", "/sbin", "/usr", "/System", "/Library", "/opt",
	"/private/etc", "/private/var/db", "/dev",
	// /bin/sh reads which shell to run from /private/var/select/sh.
	"/private/var/select",
	// /etc/resolv.conf links here, for resolvers that read it.
	"/private/var/run/resolv.conf",
}

// containerEngines are where Docker Desktop, OrbStack, Colima, Lima, Rancher
// Desktop and Podman keep their sockets and state, relative to the user's
// home. A step that reached one could start a container outside the sandbox.
var containerEngines = []string{
	".docker", ".orbstack", ".colima", ".lima", ".rd",
	".local/share/containers", ".config/containers",
	"Library/Containers/com.docker.docker", "Library/Group Containers/group.com.docker",
}

// hostContainerEngines are the container-engine sockets outside the home.
var hostContainerEngines = []string{"/private/var/run/docker.sock", "/private/var/run/podman"}

// Policy is what one sandboxed process may touch beyond the fixed rules of the
// profile. Every path is canonical: Seatbelt sees /private/tmp, never /tmp.
type Policy struct {
	// Read lists paths whose contents can be read.
	Read []string
	// Write lists paths that can be read and written.
	Write []string
	// ReadOnly lists paths that can be read but not written, even under
	// Write.
	ReadOnly []string
	// Pinned lists directories that cannot be removed or renamed, though
	// what is in them can change, so no read-only path below one can be
	// moved away and replaced.
	Pinned []string
	// Deny lists paths that cannot be touched, even under Read or Write.
	Deny []string
	// Tag marks every denial in the unified log, so a watch finds this
	// policy's denials among every other process's.
	Tag string
}

// Wrap returns the command that runs command inside the policy. The paths
// reach Seatbelt only as -D parameters, so no path can change the profile.
func (p Policy) Wrap(command []string) []string {
	args := []string{Executable, "-p", p.profile(), "-D", "TAG=" + p.Tag}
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

// Check applies a trivial profile. It fails when this process cannot sandbox
// its children, as inside another sandbox: Seatbelt profiles do not nest.
func Check() error {
	output, err := exec.Command(Executable, "-p", "(version 1)(allow default)", "--", "/usr/bin/true").CombinedOutput()
	if err == nil {
		return nil
	}
	reason := strings.TrimSpace(string(output))
	if reason == "" {
		reason = err.Error()
	}
	return fmt.Errorf("sandbox: %s cannot apply a profile (%s). Seatbelt sandboxes do not nest, so a runner inside one cannot sandbox its steps; start the runner outside any sandbox, or set sandbox.enabled: false in runner.yaml", Executable, reason)
}

// Options configure a Seatbelt.
type Options struct {
	// Read and Write are the extra canonical paths from runner.yaml.
	Read  []string
	Write []string
	// Home is the user's real home. Steps cannot read it, and its container
	// engines are denied even when Read or Write would allow them.
	Home string
	// Protect lists the runner's own secrets, such as its token file and
	// data directory. No PATH entry that holds one becomes readable.
	Protect []string
}

// Seatbelt runs a local runner's steps under macOS Seatbelt.
type Seatbelt struct {
	home    string
	read    []string
	write   []string
	deny    []string
	protect []string
}

// New checks that this process can sandbox its children and works out what
// every run may read.
func New(options Options) (*Seatbelt, error) {
	if err := Check(); err != nil {
		return nil, err
	}
	home, err := filepath.EvalSymlinks(options.Home)
	if err != nil {
		return nil, fmt.Errorf("sandbox: resolve home directory: %w", err)
	}
	seatbelt := &Seatbelt{home: home, write: slices.Clone(options.Write)}
	seatbelt.read = append(slices.Clone(systemPaths), options.Read...)
	for _, path := range options.Protect {
		resolved := canonicalPath(path)
		seatbelt.protect = append(seatbelt.protect, resolved)
		// A protected file, such as the token, is denied outright. A
		// protected directory holds the runs themselves, so it is only
		// kept off the readable paths.
		if info, err := os.Stat(resolved); err == nil && !info.IsDir() {
			seatbelt.deny = append(seatbelt.deny, resolved)
		}
	}
	// The runner puts its own directory on PATH so steps can run jidoka.
	// Only the binary is readable, never what sits beside it.
	if executable, err := os.Executable(); err == nil {
		seatbelt.read = append(seatbelt.read, canonicalPath(executable))
	}
	if developer := developerDirectory(); developer != "" {
		seatbelt.read = append(seatbelt.read, developer)
	}
	for _, engine := range containerEngines {
		seatbelt.deny = append(seatbelt.deny, filepath.Join(home, filepath.FromSlash(engine)))
	}
	seatbelt.deny = append(seatbelt.deny, hostContainerEngines...)
	// Podman keeps its machine sockets in the user's temporary directory.
	if temporary, err := filepath.EvalSymlinks(os.TempDir()); err == nil {
		seatbelt.deny = append(seatbelt.deny, filepath.Join(temporary, "podman"))
	}
	return seatbelt, nil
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

// Prepare makes the run's private temporary directory and the mktemp shim
// under root, and returns the policy for the run's steps and their
// environment. root is the run's own directory: its steps may write all of it
// but readOnly and the shim, which come first on PATH and stand in for
// programs.
func (s *Seatbelt) Prepare(root string, readOnly, environment []string) (Policy, []string, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Policy{}, nil, fmt.Errorf("sandbox: resolve run directory: %w", err)
	}
	temporary, shims := filepath.Join(root, "tmp"), filepath.Join(root, "bin")
	for _, directory := range []string{temporary, shims} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return Policy{}, nil, fmt.Errorf("sandbox: %w", err)
		}
	}
	if err := os.WriteFile(filepath.Join(shims, "mktemp"), mktempShim, 0o700); err != nil {
		return Policy{}, nil, fmt.Errorf("sandbox: %w", err)
	}
	path := shims
	if inherited := lookupEnv(environment, "PATH"); inherited != "" {
		path += string(os.PathListSeparator) + inherited
	}
	environment = setEnv(environment, map[string]string{
		"PATH":   path,
		"TMPDIR": temporary,
		// Claude Code ignores TMPDIR.
		"CLAUDE_CODE_TMPDIR": temporary,
		// The xcrun behind /usr/bin/git caches tool paths in this file.
		"xcrun_db": filepath.Join(temporary, "xcrun_db"),
	})
	tag := make([]byte, 12)
	if _, err := rand.Read(tag); err != nil {
		return Policy{}, nil, fmt.Errorf("sandbox: %w", err)
	}
	policy := Policy{
		Read:     s.readable(root, filepath.SplitList(path)),
		Write:    append([]string{root}, s.write...),
		ReadOnly: append([]string{shims}, readOnly...),
		Pinned:   pinned(root, append([]string{shims}, readOnly...)),
		Deny:     slices.Clone(s.deny),
		Tag:      "jidoka-" + hex.EncodeToString(tag),
	}
	return policy, environment, nil
}

// readable is what a run's steps may read: the system, the extra read paths,
// every PATH entry and the install root of each program linked from one. A
// PATH entry can never open the user's home or the run's own data directory:
// those would expose every other file and every other run.
func (s *Seatbelt) readable(root string, path []string) []string {
	exposes := func(directory string) bool {
		return within(s.home, directory) || within(root, directory) ||
			slices.ContainsFunc(s.protect, func(secret string) bool { return within(secret, directory) })
	}
	var found []string
	for _, entry := range path {
		if !filepath.IsAbs(entry) {
			continue
		}
		directory, err := filepath.EvalSymlinks(entry)
		if err != nil || exposes(directory) {
			continue
		}
		found = append(found, directory)
		entries, err := os.ReadDir(directory)
		if err != nil {
			continue
		}
		for _, program := range entries {
			if program.Type()&os.ModeSymlink == 0 {
				continue
			}
			target, err := filepath.EvalSymlinks(filepath.Join(directory, program.Name()))
			if err == nil && !exposes(installRoot(target)) {
				found = append(found, installRoot(target))
			}
		}
	}
	return covering(append(slices.Clone(s.read), found...))
}

// pinned are root and every directory between it and a read-only path in it.
func pinned(root string, readOnly []string) []string {
	found := []string{root}
	for _, path := range readOnly {
		if !within(path, root) {
			continue
		}
		for directory := filepath.Dir(path); directory != root && within(directory, root); directory = filepath.Dir(directory) {
			if !slices.Contains(found, directory) {
				found = append(found, directory)
			}
		}
	}
	return found
}

// canonicalPath resolves path's symlinks, or makes it absolute when it does
// not exist yet.
func canonicalPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	if absolute, err := filepath.Abs(path); err == nil {
		return absolute
	}
	return path
}

// installRoot is the directory a linked program was installed into: the
// directory holding it, or for a program in a bin directory, the one above.
func installRoot(program string) string {
	directory := filepath.Dir(program)
	if filepath.Base(directory) == "bin" {
		return filepath.Dir(directory)
	}
	return directory
}

// within reports whether path is directory or inside it.
func within(path, directory string) bool {
	if directory == "/" {
		return true
	}
	return path == directory || strings.HasPrefix(path, directory+"/")
}

// covering drops every path another path in the list already covers.
func covering(paths []string) []string {
	sorted := slices.Clone(paths)
	slices.SortFunc(sorted, func(a, b string) int { return len(a) - len(b) })
	kept := []string{}
	for _, path := range sorted {
		if !slices.ContainsFunc(kept, func(directory string) bool { return within(path, directory) }) {
			kept = append(kept, path)
		}
	}
	slices.Sort(kept)
	return kept
}

func lookupEnv(environment []string, name string) string {
	value := ""
	for _, entry := range environment {
		if found, ok := strings.CutPrefix(entry, name+"="); ok {
			value = found
		}
	}
	return value
}

// setEnv replaces every entry for each name with the given value.
func setEnv(environment []string, values map[string]string) []string {
	result := slices.DeleteFunc(slices.Clone(environment), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		_, replaced := values[name]
		return replaced
	})
	for _, name := range slices.Sorted(maps.Keys(values)) {
		result = append(result, name+"="+values[name])
	}
	return result
}
