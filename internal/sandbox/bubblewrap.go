package sandbox

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

var bubblewrap = backend{
	launcher: bubblewrapLauncher,
	systemPaths: func() []string {
		return []string{"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32", "/etc", "/opt"}
	},
	hostEngines: []string{
		"/run/docker.sock", "/var/run/docker.sock", "/run/containerd", "/run/podman",
		// Rootless Docker and Podman keep theirs in the user's runtime directory.
		filepath.Join("/run/user", strconv.Itoa(os.Getuid()), "docker.sock"),
		filepath.Join("/run/user", strconv.Itoa(os.Getuid()), "podman"),
	},
	wrap: bubblewrapCommand,
	// A denied path is absent, so the step's own error names it.
	watch: func(Policy) func(bool) string { return func(bool) string { return "" } },
}

// A runner that runs as root would keep every capability inside, so they are dropped. The flags
// leave out --die-with-parent. bwrap dies on the SIGTERM that stops a step that timed out, and the
// flag would then kill the step before it could clean up.
var bubblewrapNamespaces = []string{"--unshare-all", "--share-net", "--cap-drop", "ALL"}

// Every path is an argument of its own, so no path can change another flag. Each mount covers those
// before it, so the denials come last.
func bubblewrapCommand(launcher string, p Policy, command []string) []string {
	args := append([]string{launcher}, bubblewrapNamespaces...)
	var mounted []string
	for _, path := range p.Read {
		// A system directory that links elsewhere, such as /bin to usr/bin,
		// stays a link.
		if target, err := os.Readlink(path); err == nil {
			args = append(args, "--symlink", target, path)
			continue
		}
		if moved(path) {
			continue
		}
		args = append(args, "--ro-bind-try", path, path)
		mounted = append(mounted, path)
	}
	// A step can replace a folder in another folder of Write, so only the outer one gets a mount.
	for _, path := range covering(p.Write) {
		if moved(path) {
			continue
		}
		args = append(args, "--bind-try", path, path)
		mounted = append(mounted, path)
	}
	// A mount point cannot be renamed or removed, so each held folder and each
	// pin is mounted on itself.
	folders := slices.Concat(p.Held, p.aboveEngines())
	slices.Sort(folders)
	for _, path := range slices.Compact(folders) {
		if info, err := os.Lstat(path); err == nil && info.IsDir() && !moved(path) && p.closedAbove(path) == "" {
			args = append(args, "--bind", path, path)
		}
	}
	args = append(args, p.hide(p.Protect, mounted)...)
	// The first pin is the run, which this opens again below a protected folder.
	for _, path := range p.Pinned {
		args = append(args, "--bind", path, path)
	}
	for _, path := range p.ReadOnly {
		args = append(args, "--ro-bind", path, path)
	}
	args = append(args, "--proc", "/proc", "--dev", "/dev")
	args = append(args, p.hide(p.Deny, mounted)...)
	// Without this, a step could write the empty root that holds the mounts.
	args = append(args, "--remount-ro", "/", "--")
	return append(args, command...)
}

func (p Policy) aboveEngines() []string {
	var engines []string
	for _, engine := range p.Deny {
		if _, err := os.Lstat(engine); err == nil {
			engines = append(engines, engine)
		}
	}
	return slices.DeleteFunc(slices.Clone(p.Kept), func(folder string) bool {
		return !slices.ContainsFunc(engines, func(engine string) bool { return within(engine, folder) })
	})
}

func moved(path string) bool {
	resolved, err := filepath.EvalSymlinks(path)
	return err == nil && resolved != path
}

// bwrap runs as the user of the step, and cannot mount below a folder that this user cannot pass.
func (p Policy) closedAbove(path string) string {
	if p.user == nil {
		return ""
	}
	return closedAbove(path, p.user)
}

func (p Policy) hide(paths, mounted []string) []string {
	var args []string
	for _, path := range paths {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			continue
		}
		resolved = cmp.Or(p.closedAbove(resolved), resolved)
		// Only a path the step could otherwise reach is hidden. A mount on
		// any other would make its mount point in a directory of the host.
		if !slices.ContainsFunc(mounted, func(directory string) bool { return within(resolved, directory) }) {
			continue
		}
		if info, err := os.Stat(resolved); err == nil && info.IsDir() {
			args = append(args, "--tmpfs", resolved)
		} else {
			args = append(args, "--ro-bind", "/dev/null", resolved)
		}
	}
	return args
}

// Root can make namespaces where another user cannot, so the probe runs as the user steps run as.
func bubblewrapLauncher(user *syscall.Credential) (string, error) {
	launcher, err := exec.LookPath("bwrap")
	if errors.Is(err, exec.ErrDot) || (err == nil && !filepath.IsAbs(launcher)) {
		return "", fmt.Errorf("sandbox: PATH finds bwrap at %s, relative to the working directory. Name its directory on PATH by an absolute path, or set sandbox.enabled: false in runner.yaml", launcher)
	}
	if err != nil {
		return "", errors.New("sandbox: bwrap is not on PATH. Install the bubblewrap package, or set sandbox.enabled: false in runner.yaml")
	}
	probe := append(slices.Clone(bubblewrapNamespaces), "--ro-bind", "/", "/", "--proc", "/proc", "--dev", "/dev", "--", launcher, "--version")
	command := exec.Command(launcher, probe...)
	command.SysProcAttr = &syscall.SysProcAttr{Credential: user}
	output, err := command.CombinedOutput()
	if err == nil {
		return launcher, nil
	}
	reason := strings.TrimSpace(string(output))
	if reason == "" {
		reason = err.Error()
	}
	return "", fmt.Errorf("sandbox: %s cannot sandbox steps (%s). bwrap needs unprivileged user namespaces: kernel.unprivileged_userns_clone=0 turns them off, and kernel.apparmor_restrict_unprivileged_userns=1 allows them only to a program with an AppArmor profile that permits them. It also needs to mount /proc, which systemd's ProtectKernelTunables and ProtectKernelLogs prevent. Fix the cause, or set sandbox.enabled: false in runner.yaml", launcher, reason)
}
