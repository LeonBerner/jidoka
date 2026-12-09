//go:build darwin || linux

package sandbox

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// shortTempDir is a directory with a path short enough for a Unix socket,
// which t.TempDir under /var/folders is not.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "sb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// accepted reports whether anything connects to listener within a second.
func accepted(listener net.Listener) bool {
	result := make(chan bool, 1)
	go func() {
		connection, err := listener.Accept()
		if err == nil {
			_ = connection.Close()
		}
		result <- err == nil
	}()
	select {
	case ok := <-result:
		return ok
	case <-time.After(time.Second):
		return false
	}
}

// The runner's token is denied to steps even under a path they may read. On
// macOS reading it fails; on Linux it reads as empty.
func TestStepsCannotReadTheRunnersToken(t *testing.T) {
	readable := shortTempDir(t)
	token := filepath.Join(readable, "runner.token")
	if err := os.WriteFile(token, []byte("mch_secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	sandbox, err := New(Options{Home: t.TempDir(), Read: []string{readable}, Protect: []string{token}})
	if err != nil {
		t.Skipf("no sandbox here: %v", err)
	}
	policy, environment, err := sandbox.Prepare(shortTempDir(t), nil, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	args := policy.Wrap([]string{"/bin/cat", token})
	command := exec.Command(args[0], args[1:]...)
	command.Env = environment
	if output, err := command.Output(); len(output) != 0 {
		t.Fatalf("a step read the token: %q, %v", output, err)
	}
}

// A step may reach hosts over IP and its run's own sockets, but not a Unix
// socket elsewhere: tmux, an ssh agent or a gpg agent there would run
// commands for it outside the sandbox. On Linux this holds for sockets with a
// path, not for abstract sockets, which belong to the network namespace the
// step shares with the host.
func TestStepsReachIPHostsButNoUnixSocketOutsideTheirRun(t *testing.T) {
	if _, err := os.Stat("/usr/bin/nc"); err != nil {
		t.Skipf("no /usr/bin/nc here: %v", err)
	}
	sandbox, err := New(Options{Home: t.TempDir()})
	if err != nil {
		t.Skipf("no sandbox here: %v", err)
	}
	root := shortTempDir(t)
	policy, environment, err := sandbox.Prepare(root, nil, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	connect := func(t *testing.T, network, address string) bool {
		t.Helper()
		listener, err := net.Listen(network, address)
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		flags := []string{"-U", address}
		if network == "tcp" {
			host, port, _ := net.SplitHostPort(listener.Addr().String())
			flags = []string{host, port}
		}
		args := policy.Wrap(append([]string{"/usr/bin/nc", "-w", "1"}, flags...))
		command := exec.Command(args[0], args[1:]...)
		command.Env = environment
		command.Stdin = nil
		done := make(chan bool, 1)
		go func() { done <- accepted(listener) }()
		_ = command.Run()
		return <-done
	}
	if !connect(t, "tcp", "127.0.0.1:0") {
		t.Error("a step could not reach a host over IP")
	}
	if !connect(t, "unix", filepath.Join(root, "own.sock")) {
		t.Error("a step could not reach a socket in its own run")
	}
	if connect(t, "unix", filepath.Join(shortTempDir(t), "agent.sock")) {
		t.Error("a step reached a Unix socket outside its run")
	}
}
