//go:build darwin || linux

package agentrunner

import (
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	agentFolder = "tmp/launchd.AbCd"
	agentSocket = agentFolder + "/Listeners"
	listenAt    = `perl -MIO::Socket::UNIX -e 'IO::Socket::UNIX->new(Local => $ARGV[0], Listen => 1) or die "$!\n"' `
)

func (p protectedHome) agent(t *testing.T) string {
	t.Helper()
	socket := p.path(agentSocket)
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("signed")) })}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	t.Setenv("SSH_AUTH_SOCK", socket)
	if answer := askAgent(socket); answer != "signed" {
		t.Fatalf("the agent of the test answers %q", answer)
	}
	return socket
}

func askAgent(socket string) string {
	output, _ := exec.Command("curl", "-sS", "--unix-socket", socket, "http://agent/").CombinedOutput()
	return string(output)
}

func (p protectedHome) other(t *testing.T) string {
	t.Helper()
	if err := os.MkdirAll(p.path("other"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p.path("other")
}

func (p protectedHome) withAgentPaths(script string) string {
	return "tmp=" + quote(p.path("tmp")) + " folder=" + quote(p.path(agentFolder)) + " socket=" + quote(p.path(agentSocket)) + " other=" + quote(p.path("other")) + "\nask() { curl -sS --unix-socket \"$1\" http://agent/; }\n(\n" + script + "\n) || true"
}

func TestNoStepUsesTheSSHAgent(t *testing.T) {
	p := newProtectedHome(t)
	socket := p.agent(t)
	t.Setenv("SSH_AUTH_SOCK", p.link(t, socket, "to-agent"))
	s := p.start(t, p.settings(Sandbox{Read: []string{p.home}}))
	for _, name := range []string{socket, p.path("to-agent")} {
		if _, output := s.run(t, `echo "agent=$SSH_AUTH_SOCK"; curl -sS --unix-socket `+quote(name)+" http://agent/"); !strings.HasPrefix(output, "agent=\n") || strings.Contains(output, "signed") {
			t.Errorf("a step reached the SSH agent at %s:\n%s", name, output)
		}
	}
}

func TestSandboxWriteGivesNoStepTheSSHAgent(t *testing.T) {
	around := []string{"tmp", "other"}
	for _, test := range []struct {
		name   string
		write  []string
		script string
	}{
		{"use", around, `ask "$socket"`},
		{"use when sandbox.write names its folder", []string{agentFolder, "other"}, `ask "$socket"`},
		{"use when sandbox.write names the socket", []string{agentSocket, "other"}, `ask "$socket"`},
		{"use through a link", around, `ln -s "$folder" "$other/link" && ask "$other/link/Listeners"`},
		{"use through a hard link", around, `ln "$socket" "$other/hard" && ask "$other/hard"`},
		{"change its mode", around, `chmod 777 "$socket"`},
		{"move the socket", around, `mv "$socket" "$folder/moved" && ask "$folder/moved"`},
		{"move its folder", around, `mv "$folder" "$tmp/moved" && ask "$tmp/moved/Listeners"`},
		{"move the folder in sandbox.write", around, `mv "$tmp" "$other/moved" && ask "$other/moved/launchd.AbCd/Listeners"`},
		{"replace the socket", around, listenAt + `"$other/mine" && mv -f "$other/mine" "$socket"`},
		{"delete the socket and listen there", around, `rm -f "$socket"; ` + listenAt + `"$socket"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newProtectedHome(t)
			socket := p.agent(t)
			p.other(t)
			before, err := os.Stat(socket)
			if err != nil {
				t.Fatal(err)
			}
			var write []string
			for _, path := range test.write {
				write = append(write, p.path(path))
			}
			s := p.start(t, p.settings(Sandbox{Write: write}))
			if output := s.mustSucceed(t, p.withAgentPaths(test.script)); strings.Contains(output, "signed") {
				t.Errorf("a step used the SSH agent")
			}
			if after, err := os.Stat(socket); err != nil || !os.SameFile(before, after) || after.Mode() != before.Mode() || askAgent(socket) != "signed" {
				t.Errorf("a step changed what listens at %s: %v", socket, err)
			}
		})
	}
}

func TestAStepUsesTheRestOfTheFolderAroundTheSSHAgent(t *testing.T) {
	p := newProtectedHome(t)
	p.agent(t)
	s := p.start(t, p.settings(Sandbox{Write: []string{p.path("tmp"), p.other(t)}}))
	script := `cd "$tmp" && mkdir -p "$tmp/a/b" "$folder/a" && echo kept > a/b/file && mv a/b/file "$folder/a/file" && mv a c && ` +
		`mv "$folder/a" "$other/a" && cat "$other/a/file" && rm "$other/a/file" && ` + listenAt + `"$tmp/own" && rm "$tmp/own" && echo done`
	if output := s.mustSucceed(t, p.withAgentPaths(script)); output != "kept\ndone\n" {
		t.Fatalf("output = %q", output)
	}
}
