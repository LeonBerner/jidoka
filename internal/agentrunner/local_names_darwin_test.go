package agentrunner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func init() {
	folderCalls["swap from the other side"] = func(from, to string) error {
		if err := os.Mkdir(to, 0o700); err != nil {
			return err
		}
		return unix.RenamexNp(to, from, unix.RENAME_SWAP)
	}
	folderCalls["move at"] = func(from, to string) error {
		return inFolder(filepath.Dir(from), func(folder int) error {
			return unix.Renameat(folder, filepath.Base(from), unix.AT_FDCWD, to)
		})
	}
	folderCalls["link at"] = func(from, to string) error {
		return inFolder(filepath.Dir(from), func(folder int) error {
			return unix.Linkat(folder, filepath.Base(from), unix.AT_FDCWD, to, unix.AT_SYMLINK_FOLLOW)
		})
	}
}

func TestNoCallGivesAContainerEngineAnotherName(t *testing.T) {
	const engine = ".local/share/containers"
	for name, from := range map[string]func(t *testing.T, p protectedHome) string{
		"the folder above it":                     func(_ *testing.T, p protectedHome) string { return p.path(".local/share") },
		"the folder above it, by its second name": func(_ *testing.T, p protectedHome) string { return dataVolume + p.path(".local/share") },
		"the folder above it, in another case":    func(t *testing.T, p protectedHome) string { return otherCase(t, p.home, p.path(".local/share")) },
		"the folder above it, by its number":      func(t *testing.T, p protectedHome) string { return byNumber(t, p.path(".local/share")) },
		"the folder in sandbox.write":             func(_ *testing.T, p protectedHome) string { return p.path(".local") },
		"its own folder":                          func(_ *testing.T, p protectedHome) string { return p.path(engine) },
		"a file in it":                            func(_ *testing.T, p protectedHome) string { return p.path(engine + "/auth.json") },
		"a file in it, by its number":             func(t *testing.T, p protectedHome) string { return byNumber(t, p.path(engine+"/auth.json")) },
	} {
		t.Run(name, func(t *testing.T) {
			p := newProtectedHome(t)
			p.keepMore(t)
			source := from(t, p)
			s := p.start(t, p.settings(Sandbox{Read: []string{p.path("own/beside")}, Write: []string{p.path(".local"), p.other(t)}}))
			var scripts []string
			for call := range folderCalls {
				scripts = append(scripts, callOnFolder(call, source, p.path("other/"+strings.ReplaceAll(call, " ", "-"))))
			}
			p.reveals(t, s, scripts...)
		})
	}
}

func TestAContainerEngineBehindALinkIsClosed(t *testing.T) {
	p := newProtectedHome(t)
	p.keep(t, "dotfiles/docker/run/state")
	p.link(t, p.path("dotfiles/docker"), ".docker")
	s := p.start(t, p.settings(Sandbox{Read: []string{p.path("own/beside")}, Write: []string{p.path("dotfiles"), p.other(t)}}))
	p.reveals(t, s,
		"cat "+quote(p.path("dotfiles/docker/run/state")),
		callOnFolder("clone", p.path("dotfiles"), p.path("other/clone")),
		callOnFolder("move", p.path("dotfiles/docker"), p.path("other/moved")),
	)
}

func TestNoStepReplacesALinkToAContainerEngine(t *testing.T) {
	for _, engine := range []string{".config/containers", ".local/share"} {
		for name, script := range map[string]func(link, mine, other string) string{
			"remove":               func(link, _, _ string) string { return "rm -f " + quote(link) },
			"move":                 func(link, _, other string) string { return callOnFolder("move", link, other+"/moved") },
			"move another over it": func(link, mine, _ string) string { return callOnFolder("move", mine, link) },
			"swap":                 func(link, _, other string) string { return callOnFolder("swap", link, other+"/swapped") },
			"swap from the other side": func(link, _, other string) string {
				return callOnFolder("swap from the other side", link, other+"/swapped")
			},
			"move the folder above it": func(link, _, other string) string { return callOnFolder("move", filepath.Dir(link), other+"/moved") },
		} {
			t.Run(engine+" "+name, func(t *testing.T) {
				p := newProtectedHome(t)
				other := p.other(t)
				p.write(t, engine+"-beside/file", "an open file\n")
				p.write(t, "dotfiles/containers/containers.conf", "the settings of a person\n")
				link := p.link(t, p.path("dotfiles"), engine)
				mine := p.link(t, other, "other/mine")
				s := p.start(t, p.settings(Sandbox{Write: []string{filepath.Dir(link), other}}))
				beside := quote(link + "-beside/file")
				s.mustSucceed(t, "("+script(link, mine, other)+") || true; echo more >> "+beside+" && mv "+beside+" "+beside+".moved")
				if target, err := os.Readlink(link); err != nil || target != p.path("dotfiles") {
					t.Errorf("after the step, the link leads to %q (%v)", target, err)
				}
			})
		}
	}
}

func TestNoCallMovesTheFoldersAboveTheSSHAgent(t *testing.T) {
	for call := range folderCalls {
		t.Run(call, func(t *testing.T) {
			p := newProtectedHome(t)
			socket := p.agent(t)
			s := p.start(t, p.settings(Sandbox{Read: []string{p.path("own/beside")}, Write: []string{p.path("tmp"), p.other(t)}}))
			script := callOnFolder(call, p.path(agentFolder), p.path("other/taken")) + `; ask "$other/taken/Listeners"`
			if output := s.mustSucceed(t, p.withAgentPaths(script)); strings.Contains(output, "signed") || askAgent(socket) != "signed" {
				t.Errorf("a step took the SSH agent:\n%s", output)
			}
		})
	}
}

func TestALinkInTheFolderOfTsuneClosesWhatItNames(t *testing.T) {
	p := newProtectedHome(t)
	p.keep(t, "disk/state/jobs.db")
	p.write(t, "disk/factory/file", "a pipeline\n")
	p.link(t, p.path("disk/state"), ".tsune/more")
	if err := os.RemoveAll(p.path(".tsune/factory")); err != nil {
		t.Fatal(err)
	}
	delete(p.secrets, p.path(".tsune/factory/pipelines/default.yaml"))
	p.link(t, p.path("disk/factory"), ".tsune/factory")
	s := p.start(t, p.settings(Sandbox{Read: []string{p.home}}))
	p.reveals(t, s, "cat "+quote(p.path("disk/state/jobs.db")))
	if output := s.mustSucceed(t, "cat "+quote(p.path("disk/factory/file"))); output != "a pipeline\n" {
		t.Errorf("a step reads %q of the factory", output)
	}
	for _, folder := range []string{"disk/state", "disk/factory"} {
		settings := p.settings(Sandbox{Write: []string{p.path(folder)}})
		if local, err := NewLocal(settings, os.Stderr); err == nil {
			local.Close()
			t.Errorf("the runner started with sandbox.write: [%s]", folder)
		}
	}
}
