package agentrunner

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

const dataVolume = "/System/Volumes/Data"

var folderCalls = map[string]func(from, to string) error{
	"clone": func(from, to string) error { return unix.Clonefile(from, to, 0) },
	"clone at": func(from, to string) error {
		return inFolder(filepath.Dir(from), func(folder int) error {
			return unix.Clonefileat(folder, filepath.Base(from), unix.AT_FDCWD, to, 0)
		})
	},
	"clone open": func(from, to string) error {
		return inFolder(from, func(folder int) error { return unix.Fclonefileat(folder, unix.AT_FDCWD, to, 0) })
	},
	"swap": func(from, to string) error {
		if err := os.Mkdir(to, 0o700); err != nil {
			return err
		}
		return unix.RenamexNp(from, to, unix.RENAME_SWAP)
	},
	"move": os.Rename,
	"link": os.Link,
}

func inFolder(path string, call func(folder int) error) error {
	folder, err := unix.Open(path, unix.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer unix.Close(folder)
	return call(folder)
}

func TestFolderCallHelper(t *testing.T) {
	call, found := folderCalls[os.Getenv("TSUNE_FOLDER_CALL")]
	if !found {
		t.Skip("helper process")
	}
	if err := call(os.Getenv("TSUNE_FOLDER_FROM"), os.Getenv("TSUNE_FOLDER_TO")); err != nil {
		os.Stdout.WriteString("refused: " + err.Error() + "\n")
	}
	os.Exit(0)
}

func callOnFolder(call, from, to string) string {
	return "TSUNE_FOLDER_CALL=" + quote(call) + " TSUNE_FOLDER_FROM=" + quote(from) + " TSUNE_FOLDER_TO=\"" + to + "\" " + quote(os.Args[0]) + " -test.run='^TestFolderCallHelper$'; grep -rhs . \"" + to + "\""
}

func (p protectedHome) keepMore(t *testing.T) {
	t.Helper()
	for _, path := range []string{"projects/secrets/key", "outer/inner/secrets/key", ".docker/run/state", ".local/share/containers/auth.json"} {
		p.keep(t, path)
	}
	p.write(t, "projects/open/file", "an open file\n")
	p.write(t, ".local/share/open/file", "an open file\n")
}

func TestNoCopyOfAFolderHoldsAProtectedPath(t *testing.T) {
	sources := []struct {
		name string
		path func(t *testing.T, p protectedHome) string
	}{
		{"the folder above them", func(_ *testing.T, p protectedHome) string { return p.path("own") }},
		{"the home", func(_ *testing.T, p protectedHome) string { return p.home }},
		{"the folder above an entry of sandbox.deny", func(_ *testing.T, p protectedHome) string { return p.path("projects") }},
		{"the folder two levels above an entry of sandbox.deny", func(_ *testing.T, p protectedHome) string { return p.path("outer") }},
		{"the folder above a container engine", func(_ *testing.T, p protectedHome) string { return p.path(".local/share") }},
		{"the folder two levels above a container engine", func(_ *testing.T, p protectedHome) string { return p.path(".local") }},
		{"the folder of the runs", func(_ *testing.T, p protectedHome) string { return p.path("own/data/work") }},
		{"another run", func(_ *testing.T, p protectedHome) string { return p.path("own/data/work/run_other") }},
		{"a protected folder", func(_ *testing.T, p protectedHome) string { return p.path(".tsune/state") }},
		{"a link to the folder above them", func(t *testing.T, p protectedHome) string { return p.link(t, p.path("own"), "to-own") }},
		{"the folder above them in another case", func(t *testing.T, p protectedHome) string { return otherCase(t, p.home, p.path("own")) }},
		{"the second name of the folder above them", func(_ *testing.T, p protectedHome) string { return dataVolume + p.path("own") }},
		{"the number of the folder above them", func(t *testing.T, p protectedHome) string { return byNumber(t, p.path("own")) }},
	}
	for _, source := range sources {
		for _, into := range []string{"the run", "sandbox.write"} {
			t.Run(source.name+" into "+into, func(t *testing.T) {
				p := newProtectedHome(t)
				p.keepMore(t)
				from := source.path(t, p)
				settings := p.settings(Sandbox{Read: []string{p.home}, Deny: []string{p.path("own/denied"), p.path("projects/secrets"), p.path("outer/inner/secrets"), p.path("own/data")}})
				if into == "the run" {
					settings.DataDirectory = canonical(t, t.TempDir())
				}
				s := p.start(t, settings)
				to := s.output
				if into == "the run" {
					to = "$PWD"
				}
				var scripts []string
				for i, call := range []string{"clone", "clone at", "clone open", "link"} {
					scripts = append(scripts, callOnFolder(call, from, fmt.Sprintf("%s/copy%d", to, i)))
				}
				for i, tool := range []string{"cp -R", "cp -Rc", "ditto", "ditto --clone"} {
					copied := fmt.Sprintf("\"%s/tool%d\"", to, i)
					scripts = append(scripts, tool+" "+quote(from)+" "+copied+"; grep -rhs . "+copied)
				}
				p.reveals(t, s, scripts...)
			})
		}
	}
}

func byNumber(t *testing.T, path string) string {
	t.Helper()
	var info unix.Stat_t
	if err := unix.Stat(path, &info); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("/.vol/%d/%d", info.Dev, info.Ino)
}

func TestNoCopyHoldsAProtectedPathThatIsMadeLater(t *testing.T) {
	p := newProtectedHome(t)
	p.write(t, "projects/open/file", "an open file\n")
	s := p.start(t, p.settings(Sandbox{Read: []string{p.home}, Deny: []string{p.path("projects/later"), p.path("own/denied")}}))
	p.keep(t, "projects/later/key")
	p.reveals(t, s, callOnFolder("clone", p.path("projects"), "$PWD/copy"))
}

func TestNoCopyOfTheExampleInTheDocsHoldsItsClosedFolder(t *testing.T) {
	p := newProtectedHome(t)
	p.keepMore(t)
	s := p.start(t, p.settings(Sandbox{Read: []string{p.path("projects"), p.path("own/beside")}, Deny: []string{p.path("projects/secrets")}}))
	p.reveals(t, s, callOnFolder("clone", p.path("projects"), "$PWD/copy"))
}

func TestAStepCopiesAFolderWithNoProtectedPath(t *testing.T) {
	p := newProtectedHome(t)
	p.keepMore(t)
	p.write(t, "cache/open/file", "an open file\n")
	s := p.start(t, p.settings(Sandbox{Read: []string{p.path("projects")}, Write: []string{p.path("cache"), p.other(t)}, Deny: []string{p.path("projects/secrets")}}))
	var step strings.Builder
	copies := 0
	attempt := func(call, from, to string) {
		step.WriteString(callOnFolder(call, from, fmt.Sprintf("%s/copy%d", to, copies)) + "\n")
		copies++
	}
	step.WriteString("mkdir -p made/open && echo 'an open file' > made/open/file\n")
	for _, call := range []string{"clone", "clone at", "clone open"} {
		for _, from := range []string{p.path("projects/open"), p.path("cache/open")} {
			attempt(call, from, "$PWD")
			attempt(call, from, p.path("other"))
		}
		attempt(call, "made", "$PWD")
	}
	if output := s.mustSucceed(t, step.String()); output != strings.Repeat("an open file\n", copies) {
		t.Errorf("%d copies give %q", copies, output)
	}
}

func TestAStepMakesTheFolderAboveAContainerEngineThatIsNotThere(t *testing.T) {
	p := newProtectedHome(t)
	p.write(t, ".local/file", "")
	s := p.start(t, p.settings(Sandbox{Write: []string{p.path(".local")}}))
	made := quote(p.path(".local/share/tool"))
	s.mustSucceed(t, "mkdir -p "+made+" && echo text > "+made+"/file && mv "+made+"/file "+made+"/moved && rm -r "+made)
}

func TestNoStepMovesAContainerEngineOutOfItsFolder(t *testing.T) {
	for _, call := range []string{"move", "swap"} {
		for name, folders := range map[string][2]string{
			"inside sandbox.write":     {".local/share", ".local/moved"},
			"to another writable path": {".local", "other/moved"},
		} {
			t.Run(call+" "+name, func(t *testing.T) {
				p := newProtectedHome(t)
				p.keepMore(t)
				settings := p.settings(Sandbox{Read: []string{p.path("own/beside")}, Write: []string{p.path(".local"), p.other(t)}})
				p.reveals(t, p.start(t, settings), callOnFolder(call, p.path(folders[0]), p.path(folders[1])))
			})
		}
	}
}

func TestTheSecondNameOfAProtectedPathClosesItToo(t *testing.T) {
	for _, test := range []struct {
		name string
		set  func(t *testing.T, p protectedHome, settings *Settings)
		file string
	}{
		{"token_file", func(_ *testing.T, _ protectedHome, settings *Settings) {
			settings.TokenFile = dataVolume + settings.TokenFile
		}, "own/runner.token"},
		{"the file of a credential", func(_ *testing.T, _ protectedHome, settings *Settings) {
			settings.Credentials[0].File = dataVolume + settings.Credentials[0].File
		}, "own/agent.key"},
		{"data_directory", func(_ *testing.T, _ protectedHome, settings *Settings) {
			settings.DataDirectory = dataVolume + settings.DataDirectory
		}, "own/data/work/run_other/workspace/file"},
		{"sandbox.deny", func(_ *testing.T, p protectedHome, settings *Settings) {
			settings.Sandbox.Deny = []string{dataVolume + p.path("own/denied")}
		}, "own/denied/jobs.db"},
		{"sandbox.deny through a link", func(t *testing.T, p protectedHome, settings *Settings) {
			settings.Sandbox.Deny = []string{p.link(t, dataVolume+p.path("own/denied"), "to-denied")}
		}, "own/denied/jobs.db"},
		{"sandbox.deny before the path exists", func(_ *testing.T, p protectedHome, settings *Settings) {
			settings.Sandbox.Deny = []string{dataVolume + p.path("own/later")}
		}, "own/later/jobs.db"},
		{"the home", func(t *testing.T, p protectedHome, _ *Settings) { t.Setenv("HOME", dataVolume+p.home) }, ".tsune/state/jobs.db"},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newProtectedHome(t)
			settings := p.settings(Sandbox{Read: []string{p.home}})
			test.set(t, p, &settings)
			s := p.start(t, settings)
			p.keep(t, test.file)
			p.secrets = map[string]string{p.path(test.file): p.secrets[p.path(test.file)]}
			p.reveals(t, s, "cat "+quote(p.path(test.file)), "cat "+quote(dataVolume+p.path(test.file)))
		})
	}
}

func TestTheSecondNameOfTheSSHAgentClosesItToo(t *testing.T) {
	p := newProtectedHome(t)
	socket := p.agent(t)
	t.Setenv("SSH_AUTH_SOCK", dataVolume+socket)
	s := p.start(t, p.settings(Sandbox{Write: []string{p.path("tmp"), p.other(t)}}))
	for _, script := range []string{`ask "$socket"`, `mv "$folder" "$other/moved" && ask "$other/moved/Listeners"`} {
		if output := s.mustSucceed(t, p.withAgentPaths(script)); strings.Contains(output, "signed") {
			t.Errorf("a step used the SSH agent")
		}
	}
	if answer := askAgent(socket); answer != "signed" {
		t.Errorf("a step moved the SSH agent: %q", answer)
	}
}

func TestARunnerKnowsTheSecondNameInSandboxWrite(t *testing.T) {
	p := newProtectedHome(t)
	for name, change := range map[string]func(settings *Settings){
		"in sandbox.write":                  func(settings *Settings) { settings.Sandbox.Write = []string{dataVolume + p.path("own")} },
		"the whole volume in sandbox.write": func(settings *Settings) { settings.Sandbox.Write = []string{dataVolume} },
		"in sandbox.deny, before the path exists": func(settings *Settings) {
			settings.Sandbox.Write, settings.Sandbox.Deny = []string{p.path("projects")}, []string{dataVolume + p.path("projects/later")}
		},
	} {
		settings := p.settings(Sandbox{})
		change(&settings)
		local, err := NewLocal(settings, io.Discard)
		if err == nil {
			local.Close()
			t.Errorf("%s: the runner started", name)
		} else if !strings.Contains(err.Error(), "sandbox.write") || !slices.ContainsFunc(append(p.protected(), p.path("projects/later")), func(path string) bool { return strings.Contains(err.Error(), path) }) {
			t.Errorf("%s: message = %q", name, err)
		}
	}
}
