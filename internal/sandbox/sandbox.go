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

// A step that reached a container engine could start a container outside the sandbox.
var containerEngines = []string{
	".docker", ".orbstack", ".colima", ".lima", ".rd",
	".local/share/containers", ".config/containers",
	"Library/Containers/com.docker.docker", "Library/Group Containers/group.com.docker",
}

// Every path of a Policy is canonical: Seatbelt sees /private/tmp, never /tmp.
type Policy struct {
	Read  []string
	Write []string
	// ReadOnly lists paths that can be read but not written, even under
	// Write.
	ReadOnly []string
	// Pinned directories cannot be removed or renamed, so no read-only path below one can be moved
	// away and replaced.
	Pinned []string
	// Protect lists paths that cannot be read or written, even under Read or Write.
	Protect []string
	// Run stays open below a path of Protect.
	Run string
	// Held paths cannot be removed, replaced or made, so that nothing takes the place of the SSH agent.
	Held []string
	// Kept paths are the folders above a path of Deny and the links to it, and cannot be removed or renamed.
	Kept []string
	// Uncloned folders are above a path of Protect or Deny, and cannot be cloned as a whole.
	Uncloned []string
	// Deny lists paths that cannot be touched, even under Read or Write.
	Deny []string
	Tag  string

	backend  *backend
	launcher string
	user     *syscall.Credential
}

func (p Policy) Wrap(command []string) []string {
	return p.backend.wrap(p.launcher, p, command)
}

func (p Policy) Protecting(root string, paths []string) Policy {
	p.ReadOnly = slices.Concat(p.ReadOnly, paths)
	p.Pinned = slices.Clone(p.Pinned)
	for _, directory := range pinned(root, paths) {
		if !slices.Contains(p.Pinned, directory) {
			p.Pinned = append(p.Pinned, directory)
		}
	}
	return p
}

func (p Policy) Watch() (stop func(explain bool) string) {
	return p.backend.watch(p)
}

type backend struct {
	launcher    func(user *syscall.Credential) (string, error)
	systemPaths func() []string
	hostEngines []string
	shims       map[string][]byte
	environment func(temporary string) map[string]string
	wrap        func(launcher string, policy Policy, command []string) []string
	watch       func(policy Policy) (stop func(explain bool) string)
}

var backends = map[string]backend{"darwin": seatbelt, "linux": bubblewrap}

type Options struct {
	Read  []string
	Write []string
	// The container engines in Home are denied even when Read or Write would allow them.
	Home string
	// Protect lists files and directories that no step can read or write, whatever Read and Write say.
	// Below one, a step has only its own run.
	Protect []string
	// Unwritable lists files and directories that Write cannot open. A step can still read them.
	Unwritable []string
	// Agent is the socket of the SSH agent, or empty. No step can use it or put something else in its
	// place, also when Write has a folder around it.
	Agent string
	User  *syscall.Credential
}

type Sandbox struct {
	backend  *backend
	launcher string
	home     string
	read     []string
	write    []string
	deny     []string
	protect  []string
	agent    string
	user     *syscall.Credential
}

func New(options Options) (*Sandbox, error) {
	host, ok := backends[runtime.GOOS]
	if !ok {
		return nil, fmt.Errorf("sandbox: the sandbox needs macOS or Linux, and this host runs %s", runtime.GOOS)
	}
	launcher, err := host.launcher(options.User)
	if err != nil {
		return nil, err
	}
	return newOn(host, launcher, options)
}

func newOn(host backend, launcher string, options Options) (*Sandbox, error) {
	home, err := filepath.EvalSymlinks(options.Home)
	if err != nil {
		return nil, fmt.Errorf("sandbox: resolve home directory: %w", err)
	}
	if err := options.checkWrite(); err != nil {
		return nil, err
	}
	sandbox := &Sandbox{backend: &host, launcher: launcher, home: home, write: follow(options.Write), protect: named(options.Protect), agent: options.Agent, user: options.User}
	closed := options.ClosedReads()
	sandbox.read = append(host.systemPaths(), slices.DeleteFunc(follow(options.Read), func(path string) bool {
		return slices.ContainsFunc(closed, func(read ClosedRead) bool { return read.Path == path })
	})...)
	// Resolvers read `/etc/resolv.conf`, which often links outside `/etc`.
	if resolver, err := filepath.EvalSymlinks("/etc/resolv.conf"); err == nil {
		sandbox.read = append(sandbox.read, resolver)
	}
	// The runner puts its own directory on PATH so steps can run tsune.
	// Only the binary is readable, never what sits beside it.
	if executable, err := os.Executable(); err == nil {
		sandbox.read = append(sandbox.read, follow([]string{executable})...)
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

// A read-only path that does not exist yet is made an empty directory, so no step can make it.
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
	protect, deny := covering(s.protected()), covering(follow(s.deny))
	policy := Policy{
		Read:     s.readable(root, filepath.SplitList(path)),
		Write:    append([]string{root}, s.write...),
		ReadOnly: fixed,
		Pinned:   pinned(root, fixed),
		Protect:  protect,
		Run:      root,
		Held:     s.held(),
		Kept:     s.kept(deny),
		Uncloned: above(slices.Concat(protect, deny)),
		Deny:     deny,
		Tag:      "tsune-" + hex.EncodeToString(tag),
		backend:  s.backend,
		launcher: s.launcher,
		user:     s.user,
	}
	return policy, environment, nil
}

// A PATH entry can never open the user's home or the run's own data directory: those would expose
// every other file and every other run. When steps run as another user, bwrap runs as that user and
// cannot mount what that user cannot reach.
func (s *Sandbox) readable(root string, path []string) []string {
	protected := s.protected()
	exposes := func(directory string) bool {
		return within(s.home, directory) || within(root, directory) ||
			slices.ContainsFunc(protected, func(secret string) bool { return within(secret, directory) })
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
	readable := slices.DeleteFunc(covering(append(slices.Clone(s.read), found...)), func(path string) bool {
		return slices.ContainsFunc(protected, func(closed string) bool { return within(path, closed) })
	})
	if s.user != nil {
		readable = slices.DeleteFunc(readable, func(path string) bool { return !reachable(path, s.user) })
	}
	return readable
}

func reachable(path string, user *syscall.Credential) bool { return closedAbove(path, user) == "" }

func closedAbove(path string, user *syscall.Credential) string {
	closed := ""
	for directory := filepath.Dir(path); ; directory = filepath.Dir(directory) {
		if !searchable(directory, user) {
			closed = directory
		}
		if directory == filepath.Dir(directory) {
			return closed
		}
	}
}

// The owner's bits apply to the owner, and the group's to its group, even where the bits for others
// would allow more.
func searchable(directory string, user *syscall.Credential) bool {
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
	return info.Mode()&search != 0
}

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

func installRoot(program string) string {
	directory := filepath.Dir(program)
	if filepath.Base(directory) == "bin" {
		return filepath.Dir(directory)
	}
	return directory
}

// Seatbelt and the usual file system of macOS do not tell upper case from lower case.
func within(path, directory string) bool {
	if runtime.GOOS == "darwin" {
		path, directory = strings.ToLower(path), strings.ToLower(directory)
	}
	if directory == "/" {
		return true
	}
	return path == directory || strings.HasPrefix(path, directory+"/")
}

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
