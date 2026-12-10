package sandbox

import (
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

// bubblewrap enforces a Policy on Linux with bwrap. A step runs in namespaces
// of its own, on an empty root that holds only what the policy mounts, so a
// path it may not read is absent rather than refused.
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

// bubblewrapNamespaces give a step new namespaces of every kind but the
// network. A runner that runs as root would keep every capability inside, so
// they are dropped. The flags leave out --die-with-parent. bwrap dies on the
// SIGTERM that stops a step that timed out, and the flag would then kill the
// step before it could clean up.
var bubblewrapNamespaces = []string{"--unshare-all", "--share-net", "--cap-drop", "ALL"}

// bubblewrapCommand runs command under launcher, the absolute path of bwrap.
// Every path is an argument of its own, so no path can change another flag.
// Each mount covers those before it: the reads, the writes, the pins, the
// read-only paths, a fresh /proc and /dev, and the denials last.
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
		args = append(args, "--ro-bind-try", path, path)
		mounted = append(mounted, path)
	}
	for _, path := range p.Write {
		args = append(args, "--bind-try", path, path)
		mounted = append(mounted, path)
	}
	// A mount point cannot be renamed or removed, so each pin is mounted on
	// itself.
	for _, path := range p.Pinned {
		args = append(args, "--bind", path, path)
	}
	for _, path := range p.ReadOnly {
		args = append(args, "--ro-bind", path, path)
	}
	args = append(args, "--proc", "/proc", "--dev", "/dev")
	for _, path := range p.Deny {
		// Only a path the step could otherwise reach is hidden. A mount on
		// any other would make its mount point in a directory of the host.
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil || !slices.ContainsFunc(mounted, func(directory string) bool { return within(resolved, directory) }) {
			continue
		}
		if info, err := os.Stat(resolved); err == nil && info.IsDir() {
			args = append(args, "--tmpfs", resolved)
		} else {
			args = append(args, "--ro-bind", "/dev/null", resolved)
		}
	}
	// Without this, a step could write the empty root that holds the mounts.
	args = append(args, "--remount-ro", "/", "--")
	return append(args, command...)
}

// bubblewrapLauncher finds bwrap on this process's PATH and runs a trivial
// sandbox with it as user, so a runner that cannot sandbox its steps fails at
// start. Root can make namespaces where another user cannot, so the probe
// runs as the user steps run as.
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
