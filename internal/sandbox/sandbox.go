// Package sandbox confines the steps a local runner starts, so a step can
// read the system and write only its own run. Seatbelt confines them on
// macOS, and bubblewrap on Linux.
package sandbox

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

// containerEngines are where Docker Desktop, OrbStack, Colima, Lima, Rancher
// Desktop and Podman keep their sockets and state, relative to the user's
// home. A step that reached one could start a container outside the sandbox.
var containerEngines = []string{
	".docker", ".orbstack", ".colima", ".lima", ".rd",
	".local/share/containers", ".config/containers",
	"Library/Containers/com.docker.docker", "Library/Group Containers/group.com.docker",
}

// Policy is what one sandboxed process may touch beyond the fixed rules of
// its backend. Every path is canonical: Seatbelt sees /private/tmp, never
// /tmp.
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
	// Tag marks every Seatbelt denial in the unified log, so a watch finds
	// this policy's denials among every other process's.
	Tag string

	// backend enforces the policy, with launcher, the absolute path of its
	// program.
	backend  *backend
	launcher string
}

// Wrap returns the command that runs command inside the policy.
func (p Policy) Wrap(command []string) []string {
	return p.backend.wrap(p.launcher, p, command)
}

// Watch records what the policy denies from now until the returned stop is
// called. stop(false) discards what was recorded and returns "". stop(true)
// returns text naming what was denied, for the output of a process that
// failed, or "" when there is nothing to name.
func (p Policy) Watch() (stop func(explain bool) string) {
	return p.backend.watch(p)
}

// backend enforces a Policy with one operating system's sandbox.
type backend struct {
	// launcher finds the program that applies a policy, by absolute path,
	// and fails when it cannot sandbox this process's children that run as
	// user, or as this process's user when user is nil.
	launcher func(user *syscall.Credential) (string, error)
	// systemPaths are the system locations every step may read.
	systemPaths func() []string
	// hostEngines are the container-engine sockets outside the home.
	hostEngines []string
	// shims stand in for system programs, first on a run's PATH.
	shims map[string][]byte
	// environment is what a run's steps need set beside TMPDIR, given the
	// run's temporary directory.
	environment func(temporary string) map[string]string
	wrap        func(launcher string, policy Policy, command []string) []string
	watch       func(policy Policy) (stop func(explain bool) string)
}

// backends are the sandboxes of the operating systems that have one.
var backends = map[string]backend{"darwin": seatbelt, "linux": bubblewrap}

// Options configure a Sandbox.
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
	// User, when set, is the OS user steps run as, so New checks that the
	// launcher can sandbox that user's processes.
	User *syscall.Credential
}

// Sandbox runs a local runner's steps under its operating system's sandbox.
type Sandbox struct {
	backend  *backend
	launcher string
	home     string
	read     []string
	write    []string
	deny     []string
	protect  []string
	// user is the OS user steps run as, or nil for the runner's own.
	user *syscall.Credential
}

// New checks that this process can sandbox its children and works out what
// every run may read.
func New(options Options) (*Sandbox, error) {
	host, ok := backends[runtime.GOOS]
	if !ok {
		return nil, fmt.Errorf("sandbox: the sandbox needs macOS or Linux, and this host runs %s", runtime.GOOS)
	}
	launcher, err := host.launcher(options.User)
	if err != nil {
		return nil, err
	}
	home, err := filepath.EvalSymlinks(options.Home)
	if err != nil {
		return nil, fmt.Errorf("sandbox: resolve home directory: %w", err)
	}
	sandbox := &Sandbox{backend: &host, launcher: launcher, home: home, write: slices.Clone(options.Write), user: options.User}
	sandbox.read = append(host.systemPaths(), options.Read...)
	// Resolvers read /etc/resolv.conf, which often links outside /etc.
	if resolver, err := filepath.EvalSymlinks("/etc/resolv.conf"); err == nil {
		sandbox.read = append(sandbox.read, resolver)
	}
	for _, path := range options.Protect {
		resolved := canonicalPath(path)
		sandbox.protect = append(sandbox.protect, resolved)
		// A protected file, such as the token, is denied outright. A
		// protected directory holds the runs themselves, so it is only
		// kept off the readable paths.
		if info, err := os.Stat(resolved); err == nil && !info.IsDir() {
			sandbox.deny = append(sandbox.deny, resolved)
		}
	}
	// The runner puts its own directory on PATH so steps can run jidoka.
	// Only the binary is readable, never what sits beside it.
	if executable, err := os.Executable(); err == nil {
		sandbox.read = append(sandbox.read, canonicalPath(executable))
	}
	for _, engine := range containerEngines {
		sandbox.deny = append(sandbox.deny, filepath.Join(home, filepath.FromSlash(engine)))
	}
	sandbox.deny = append(sandbox.deny, host.hostEngines...)
	// Podman keeps its machine sockets in the user's temporary directory.
	if temporary, err := filepath.EvalSymlinks(os.TempDir()); err == nil {
		sandbox.deny = append(sandbox.deny, filepath.Join(temporary, "podman"))
	}
	return sandbox, nil
}

// Prepare makes the run's private temporary directory and the backend's
// shims under root, and returns the policy for the run's steps and their
// environment. root is the run's own directory: its steps may write all of it
// but readOnly and the shims, which come first on PATH and stand in for
// programs. A read-only path that does not exist yet is made an empty
// directory, so no step can make it.
func (s *Sandbox) Prepare(root string, readOnly, environment []string) (Policy, []string, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Policy{}, nil, fmt.Errorf("sandbox: resolve run directory: %w", err)
	}
	temporary := filepath.Join(root, "tmp")
	for _, directory := range append([]string{temporary}, readOnly...) {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return Policy{}, nil, fmt.Errorf("sandbox: %w", err)
		}
	}
	values := map[string]string{
		"TMPDIR": temporary,
		// Claude Code ignores TMPDIR.
		"CLAUDE_CODE_TMPDIR": temporary,
	}
	if s.backend.environment != nil {
		maps.Copy(values, s.backend.environment(temporary))
	}
	path := lookupEnv(environment, "PATH")
	fixed := slices.Clone(readOnly)
	if len(s.backend.shims) > 0 {
		shims := filepath.Join(root, "bin")
		if err := os.MkdirAll(shims, 0o700); err != nil {
			return Policy{}, nil, fmt.Errorf("sandbox: %w", err)
		}
		for name, body := range s.backend.shims {
			if err := os.WriteFile(filepath.Join(shims, name), body, 0o700); err != nil {
				return Policy{}, nil, fmt.Errorf("sandbox: %w", err)
			}
		}
		fixed = append([]string{shims}, readOnly...)
		if path == "" {
			path = shims
		} else {
			path = shims + string(os.PathListSeparator) + path
		}
		values["PATH"] = path
	}
	environment = setEnv(environment, values)
	tag := make([]byte, 12)
	if _, err := rand.Read(tag); err != nil {
		return Policy{}, nil, fmt.Errorf("sandbox: %w", err)
	}
	policy := Policy{
		Read:     s.readable(root, filepath.SplitList(path)),
		Write:    append([]string{root}, s.write...),
		ReadOnly: fixed,
		Pinned:   pinned(root, fixed),
		Deny:     slices.Clone(s.deny),
		Tag:      "jidoka-" + hex.EncodeToString(tag),
		backend:  s.backend,
		launcher: s.launcher,
	}
	return policy, environment, nil
}

// readable is what a run's steps may read: the system, the extra read paths,
// every PATH entry and the install root of each program linked from one. A
// PATH entry can never open the user's home or the run's own data directory:
// those would expose every other file and every other run. When steps run as
// another user, it leaves out what that user cannot reach: bwrap, which runs
// as that user, cannot mount it, and no step could use it.
func (s *Sandbox) readable(root string, path []string) []string {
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
	readable := covering(append(slices.Clone(s.read), found...))
	if s.user != nil {
		readable = slices.DeleteFunc(readable, func(path string) bool { return !reachable(path, s.user) })
	}
	return readable
}

// reachable reports whether user may search every directory above path. The
// owner's bits apply to the owner, and the group's to its group, even where
// the bits for others would allow more.
func reachable(path string, user *syscall.Credential) bool {
	for directory := filepath.Dir(path); ; directory = filepath.Dir(directory) {
		info, err := os.Stat(directory)
		if err != nil {
			return false
		}
		owner := info.Sys().(*syscall.Stat_t)
		search := os.FileMode(0o001)
		switch {
		case owner.Uid == user.Uid:
			search = 0o100
		case owner.Gid == user.Gid:
			search = 0o010
		}
		if info.Mode()&search == 0 {
			return false
		}
		if parent := filepath.Dir(directory); parent == directory {
			return true
		}
	}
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
