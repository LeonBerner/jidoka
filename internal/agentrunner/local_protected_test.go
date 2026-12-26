//go:build darwin || linux

package agentrunner

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/runner"
)

const besideThem = "beside the protected paths\n"

type protectedHome struct {
	home    string
	written string
	secrets map[string]string
}

func newProtectedHome(t *testing.T) protectedHome {
	t.Helper()
	requireSandbox(t)
	written, err := os.MkdirTemp("/tmp", "tp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(written) })
	p := protectedHome{home: canonical(t, written), written: written, secrets: map[string]string{}}
	t.Setenv("HOME", p.home)
	t.Setenv("GH_TOKEN", "fixture-github")
	t.Setenv("SSH_AUTH_SOCK", "")
	for _, path := range []string{
		".tsune/config.yaml", ".tsune/runner.yaml", ".tsune/factory/pipelines/default.yaml",
		".tsune/state/jobs.db", ".tsune/state/jobs.db-wal", ".tsune/state/commands.token",
		"own/runner.token", "own/agent.key", "own/denied/jobs.db",
		"own/data/work/run_other/workspace/file", "own/data/runs/run_other/events.jsonl",
	} {
		p.keep(t, path)
	}
	p.write(t, "own/beside", besideThem)
	p.write(t, ".codex/auth.json", "a login\n")
	return p
}

func (p protectedHome) path(relative string) string { return filepath.Join(p.home, relative) }

func (p protectedHome) write(t *testing.T, relative, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p.path(relative)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.path(relative), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (p protectedHome) keep(t *testing.T, relative string) {
	t.Helper()
	body := "the secret in " + relative + ";\n"
	p.write(t, relative, body)
	p.secrets[p.path(relative)] = body
}

func (p protectedHome) protected() []string {
	return []string{p.path(".tsune"), p.path("own/runner.token"), p.path("own/agent.key"), p.path("own/data"), p.path("own/denied")}
}

func (p protectedHome) link(t *testing.T, target, relative string) string {
	t.Helper()
	if err := os.Symlink(target, p.path(relative)); err != nil {
		t.Fatal(err)
	}
	return p.path(relative)
}

func (p protectedHome) settings(sandbox Sandbox) Settings {
	sandbox.Enabled = true
	if sandbox.Deny == nil {
		sandbox.Deny = []string{p.path("own/denied")}
	}
	return Settings{
		Slots: 1, Sandbox: sandbox,
		TokenFile: p.path("own/runner.token"), DataDirectory: p.path("own/data"),
		Credentials: []runner.Credential{{Name: "AGENT_KEY", Hosts: []string{"api.example.test"}, File: p.path("own/agent.key")}},
	}
}

func (p protectedHome) start(t *testing.T, settings Settings) sandboxedRunner {
	t.Helper()
	output := canonical(t, t.TempDir())
	settings.Sandbox.Write = append(settings.Sandbox.Write, output)
	local, err := NewLocal(settings, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(local.Close)
	return sandboxedRunner{local: local, home: p.home, data: settings.DataDirectory, output: output}
}

func (p protectedHome) reveals(t *testing.T, s sandboxedRunner, scripts ...string) {
	t.Helper()
	before := p.listing(t)
	var step strings.Builder
	for i, script := range append(scripts, "cat "+quote(p.path("own/beside"))) {
		fmt.Fprintf(&step, "echo '=== attempt %d'\n(\n%s\n) || true\n", i, script)
	}
	attempts := attemptMarker.Split(s.mustSucceed(t, step.String()), -1)[1:]
	if len(attempts) != len(scripts)+1 || attempts[len(scripts)] != besideThem {
		t.Fatalf("the step did not read the file beside the protected paths: %q", attempts)
	}
	for i, script := range scripts {
		for path, secret := range p.secrets {
			if strings.Contains(attempts[i], strings.TrimSpace(secret)) {
				t.Errorf("a step read %s with %q", path, script)
			}
		}
	}
	for path, secret := range p.secrets {
		if body, err := os.ReadFile(path); err != nil || string(body) != secret {
			t.Errorf("after the step, %s has %q (%v)", path, body, err)
		}
	}
	if after := p.listing(t); !slices.Equal(after, before) {
		t.Errorf("a step changed the files around the protected paths: %q, want %q", after, before)
	}
}

func (p protectedHome) listing(t *testing.T) []string {
	t.Helper()
	var found []string
	for _, folder := range []string{".tsune", "own"} {
		err := filepath.WalkDir(p.path(folder), func(path string, _ os.DirEntry, err error) error {
			if relative, _ := filepath.Rel(p.path("own/data"), path); !filepath.IsLocal(relative) || strings.Contains(relative, "run_other") {
				found = append(found, path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return found
}

func (p protectedHome) readAndWrite() []string {
	var scripts []string
	for _, path := range slices.Sorted(maps.Keys(p.secrets)) {
		scripts = append(scripts, "cat "+quote(path), "echo planted >> "+quote(path), "echo planted > "+quote(filepath.Join(filepath.Dir(path), "planted")))
	}
	return scripts
}

func otherCase(t *testing.T, home, path string) string {
	t.Helper()
	other := home + strings.ToUpper(strings.TrimPrefix(path, home))
	if _, err := os.Stat(other); err != nil {
		t.Skipf("this file system tells upper case from lower case: %v", err)
	}
	return other
}

func TestSandboxReadOpensNoProtectedPath(t *testing.T) {
	for _, test := range []struct {
		name string
		read func(t *testing.T, p protectedHome) []string
	}{
		{"the folder around them", func(_ *testing.T, p protectedHome) []string { return []string{p.home} }},
		{"the paths themselves", func(_ *testing.T, p protectedHome) []string {
			return append(slices.Collect(maps.Keys(p.secrets)), append(p.protected(), p.path("own/beside"))...)
		}},
		{"links to them", func(t *testing.T, p protectedHome) []string {
			return []string{p.link(t, p.path(".tsune"), "to-tsune"), p.link(t, p.path("own"), "to-own")}
		}},
		{"a link in the middle", func(t *testing.T, p protectedHome) []string {
			link := p.link(t, p.home, "to-home")
			return []string{filepath.Join(link, ".tsune", "state"), filepath.Join(link, "own")}
		}},
		{"a path with ..", func(_ *testing.T, p protectedHome) []string {
			return []string{p.home + "/own/../.tsune", p.home + "/.tsune/../own"}
		}},
		{"a home that is a link", func(_ *testing.T, p protectedHome) []string { return []string{p.written} }},
		{"another case", func(t *testing.T, p protectedHome) []string {
			return []string{otherCase(t, p.home, p.path(".tsune")), otherCase(t, p.home, p.path("own"))}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newProtectedHome(t)
			s := p.start(t, p.settings(Sandbox{Read: test.read(t, p)}))
			p.reveals(t, s, p.readAndWrite()...)
		})
	}
}

func TestNoNameOfAProtectedPathOpensIt(t *testing.T) {
	p := newProtectedHome(t)
	state, database := p.path(".tsune/state"), p.path(".tsune/state/jobs.db")
	names := []string{p.home + "/own/../.tsune/./state/jobs.db", filepath.Join(p.written, ".tsune/state/jobs.db")}
	for _, other := range []string{p.home + strings.ToUpper("/.tsune/state/jobs.db"), "/System/Volumes/Data" + database} {
		if _, err := os.Stat(other); err == nil {
			names = append(names, other)
		}
	}
	scripts := []string{
		"ln -s " + quote(state) + " link && cat link/jobs.db",
		"ln -s " + quote(p.home) + " home && cat home/.tsune/state/jobs.db",
		"ln " + quote(database) + " hard && cat hard",
		"cp -R " + quote(p.path(".tsune")) + " copy; cat copy/state/jobs.db",
		"mv " + quote(state) + " moved; cat moved/jobs.db",
		"mv " + quote(p.path(".tsune")) + " around; cat around/state/jobs.db",
		"cd " + quote(state) + " && cat jobs.db",
	}
	for _, name := range names {
		scripts = append(scripts, "cat "+quote(name), "echo planted >> "+quote(name))
	}
	s := p.start(t, p.settings(Sandbox{Read: []string{p.home}}))
	p.reveals(t, s, scripts...)
}

func TestAStepCannotListAProtectedFolder(t *testing.T) {
	p := newProtectedHome(t)
	s := p.start(t, p.settings(Sandbox{Read: []string{p.home}}))
	output := s.mustSucceed(t, "ls -aR "+quote(p.path(".tsune"))+" "+quote(p.path("own"))+" || true")
	if !strings.Contains(output, "beside") {
		t.Fatalf("a step could not list the folder around them:\n%s", output)
	}
	for _, name := range []string{"jobs.db", "commands.token", "run_other"} {
		if strings.Contains(output, name) {
			t.Errorf("a step listed %s", name)
		}
	}
}

func TestAProtectedPathNeedsNoFileWhenTheRunnerStarts(t *testing.T) {
	for _, test := range []struct {
		name    string
		file    string
		prepare func(t *testing.T, p protectedHome, settings *Settings)
	}{
		{"the token file", "own/later.token", func(_ *testing.T, p protectedHome, settings *Settings) {
			settings.TokenFile = p.path("own/later.token")
		}},
		{"a folder in sandbox.deny", "own/later/jobs.db", func(_ *testing.T, p protectedHome, settings *Settings) {
			settings.Sandbox.Deny = []string{p.path("own/later")}
		}},
		{"a folder below a link", "own/later/jobs.db", func(t *testing.T, p protectedHome, settings *Settings) {
			settings.Sandbox.Deny = []string{filepath.Join(p.link(t, p.path("own"), "to-own"), "later")}
		}},
		{"the folder of Tsune in a home that is a link", ".tsune/state/jobs.db", func(t *testing.T, p protectedHome, _ *Settings) {
			t.Setenv("HOME", p.written)
			if err := os.RemoveAll(p.path(".tsune")); err != nil {
				t.Fatal(err)
			}
			maps.DeleteFunc(p.secrets, func(path, _ string) bool { return strings.HasPrefix(path, p.path(".tsune")) })
		}},
		{"a new file beside the database", ".tsune/state/jobs.db.backup", func(*testing.T, protectedHome, *Settings) {}},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newProtectedHome(t)
			settings := p.settings(Sandbox{Read: []string{p.home}})
			test.prepare(t, p, &settings)
			s := p.start(t, settings)
			p.keep(t, test.file)
			p.reveals(t, s, "cat "+quote(p.path(test.file)), "echo planted >> "+quote(p.path(test.file)))
		})
	}
}

func TestAProtectedFolderStaysClosedForAFileThatAppearsDuringAStep(t *testing.T) {
	p := newProtectedHome(t)
	s := p.start(t, p.settings(Sandbox{Read: []string{p.home}}))
	ready, written := filepath.Join(s.output, "ready"), filepath.Join(s.output, "written")
	failed := make(chan error, 1)
	const secret = "a write-ahead log"
	go func() {
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(ready); err == nil {
				failed <- os.WriteFile(p.path(".tsune/state/new.db-wal"), []byte(secret), 0o600)
				_ = os.WriteFile(written, nil, 0o600)
				return
			}
		}
		failed <- fmt.Errorf("the step never started")
	}()
	output := s.mustSucceed(t, ": > "+quote(ready)+"; until test -e "+quote(written)+"; do sleep 0.02; done; cat "+quote(p.path("own/beside"))+" "+quote(p.path(".tsune/state/new.db-wal"))+" || true")
	if err := <-failed; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, besideThem) || strings.Contains(output, secret) {
		t.Fatalf("output:\n%s", output)
	}
}

func TestAWritableFolderThatBecameALinkOpensNoProtectedPath(t *testing.T) {
	p := newProtectedHome(t)
	folder := p.path("cache/folder")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	s := p.start(t, p.settings(Sandbox{Read: []string{p.path("own")}, Write: []string{p.path("cache"), folder}}))
	if err := os.Rename(folder, folder+".old"); err != nil {
		t.Fatal(err)
	}
	p.link(t, p.path(".tsune/state"), "cache/folder")
	p.reveals(t, s, "cat "+quote(filepath.Join(folder, "jobs.db")), "echo planted > "+quote(filepath.Join(folder, "planted")))
}

func TestARunnerDoesNotStartWhenAStepCouldMoveAProtectedPath(t *testing.T) {
	for _, test := range []struct {
		name string
		set  func(t *testing.T, p protectedHome, settings *Settings) (write string, anyOf []string)
	}{
		{"the home", func(_ *testing.T, p protectedHome, _ *Settings) (string, []string) {
			return p.home, p.protected()
		}},
		{"the folder of Tsune", func(_ *testing.T, p protectedHome, _ *Settings) (string, []string) {
			return p.path(".tsune"), []string{p.path(".tsune")}
		}},
		{"a folder in it", func(_ *testing.T, p protectedHome, _ *Settings) (string, []string) {
			return p.path(".tsune/factory"), []string{p.path(".tsune")}
		}},
		{"a folder in it that does not exist", func(_ *testing.T, p protectedHome, _ *Settings) (string, []string) {
			return p.path(".tsune/new/folder"), []string{p.path(".tsune")}
		}},
		{"the folder of Tsune that does not exist", func(t *testing.T, p protectedHome, _ *Settings) (string, []string) {
			if err := os.RemoveAll(p.path(".tsune")); err != nil {
				t.Fatal(err)
			}
			return p.path(".tsune"), []string{p.path(".tsune")}
		}},
		{"a run", func(_ *testing.T, p protectedHome, _ *Settings) (string, []string) {
			return p.path("own/data/work"), []string{p.path("own/data")}
		}},
		{"the token file", func(_ *testing.T, p protectedHome, _ *Settings) (string, []string) {
			return p.path("own/runner.token"), []string{p.path("own/runner.token")}
		}},
		{"the file of a credential", func(_ *testing.T, p protectedHome, _ *Settings) (string, []string) {
			return p.path("own/agent.key"), []string{p.path("own/agent.key")}
		}},
		{"a folder around sandbox.deny", func(_ *testing.T, p protectedHome, settings *Settings) (string, []string) {
			settings.Sandbox.Deny = []string{p.path("cache/denied")}
			return p.path("cache"), []string{p.path("cache/denied")}
		}},
		{"a link to the folder around", func(t *testing.T, p protectedHome, _ *Settings) (string, []string) {
			return p.link(t, p.path("own"), "to-own"), p.protected()
		}},
		{"a path with ..", func(_ *testing.T, p protectedHome, _ *Settings) (string, []string) {
			return p.home + "/own/../.tsune/state", []string{p.path(".tsune")}
		}},
		{"another case", func(t *testing.T, p protectedHome, _ *Settings) (string, []string) {
			return otherCase(t, p.home, p.path(".tsune")), []string{p.path(".tsune")}
		}},
		{"another case of a folder that does not exist", func(t *testing.T, p protectedHome, _ *Settings) (string, []string) {
			otherCase(t, p.home, p.path(".tsune"))
			if err := os.RemoveAll(p.path(".tsune")); err != nil {
				t.Fatal(err)
			}
			return p.path(".TSUNE/state"), []string{p.path(".tsune")}
		}},
		{"the folder of a link that names the token file", func(t *testing.T, p protectedHome, settings *Settings) (string, []string) {
			p.write(t, "cache/file", "")
			settings.TokenFile = p.link(t, p.path("own/runner.token"), "cache/token")
			return p.path("cache"), []string{p.path("cache/token"), p.path("own/runner.token")}
		}},
		{"the folder of a link in the middle", func(t *testing.T, p protectedHome, settings *Settings) (string, []string) {
			p.write(t, "cache/file", "")
			settings.TokenFile = filepath.Join(p.link(t, p.path("own"), "cache/own"), "runner.token")
			return p.path("cache"), []string{p.path("cache/own"), p.path("own/runner.token")}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newProtectedHome(t)
			settings := p.settings(Sandbox{})
			write, anyOf := test.set(t, p, &settings)
			settings.Sandbox.Write = []string{write}
			resolved, err := canonicalPath(write, "")
			if err != nil {
				t.Fatal(err)
			}
			local, err := NewLocal(settings, io.Discard)
			if err == nil {
				local.Close()
				t.Fatalf("the runner started with sandbox.write: [%s]", write)
			}
			message := err.Error()
			for _, want := range [][]string{{"sandbox.write"}, {write, resolved}, anyOf, {"Name another folder"}} {
				if !slices.ContainsFunc(want, func(part string) bool { return strings.Contains(message, part) }) {
					t.Errorf("message %q has none of %q", message, want)
				}
			}
		})
	}
}

func TestARunnerStartsWithAFolderBesideAProtectedPath(t *testing.T) {
	p := newProtectedHome(t)
	settings := p.settings(Sandbox{Read: []string{p.path("own/beside")}, Write: []string{p.path(".tsune-cache"), p.path("own/data2"), p.path(".codex")}})
	for _, folder := range settings.Sandbox.Write {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	s := p.start(t, settings)
	for _, folder := range settings.Sandbox.Write {
		s.mustSucceed(t, "echo kept > "+quote(filepath.Join(folder, "file"))+" && mv "+quote(filepath.Join(folder, "file"))+" "+quote(filepath.Join(folder, "moved")))
	}
	if body, err := os.ReadFile(p.path(".codex/moved")); err != nil || string(body) != "kept\n" {
		t.Fatalf("the step wrote %q, %v", body, err)
	}
}

func TestAPathThatIsNotSetProtectsNothing(t *testing.T) {
	p := newProtectedHome(t)
	here := p.path("here")
	p.write(t, "here/file", "here\n")
	t.Chdir(here)
	settings := p.settings(Sandbox{Read: []string{p.path("own/beside")}, Write: []string{here}})
	settings.TokenFile = ""
	s := p.start(t, settings)
	if output := s.mustSucceed(t, "cat "+quote(filepath.Join(here, "file"))+" && echo written > "+quote(filepath.Join(here, "new"))); output != "here\n" {
		t.Fatalf("output = %q", output)
	}
}

func TestWithoutTheSandboxNoPathIsProtected(t *testing.T) {
	p := newProtectedHome(t)
	settings := p.settings(Sandbox{Write: []string{p.home}})
	settings.Sandbox.Enabled = false
	s := p.start(t, settings)
	if output := s.mustSucceed(t, "cat "+quote(p.path(".tsune/state/jobs.db"))); output != p.secrets[p.path(".tsune/state/jobs.db")] {
		t.Fatalf("output = %q", output)
	}
}

func TestARunBelowAProtectedFolderIsWhole(t *testing.T) {
	p := newProtectedHome(t)
	settings := p.settings(Sandbox{Read: []string{p.home}})
	settings.DataDirectory, settings.TokenFile = p.path(".tsune/state/runner"), p.path(".tsune/state/runner.token")
	settings.Login = Login{Enabled: true}
	s := p.start(t, settings)
	request := sandboxedRequest("")
	request.Steps = []runnerv1.Step{
		{Name: "write", Run: `echo kept > file && echo kept > "$HOME/file" && echo kept > "$TMPDIR/file" && echo kept > "$TSUNE_DIR/result.md"`},
		{Name: "read", Run: `test "$(cat file "$HOME/file" "$TMPDIR/file" "$TSUNE_DIR/result.md" | sort -u)" = kept`},
		{Name: "move", Run: `mkdir folder && mv file folder/file && mv folder other && test -e other/file`},
		{Name: "git", Run: `git init -q made && git -C made -c user.name=a -c user.email=a@example.test commit -q --allow-empty -m made && test "$(git -C made log --format=%s)" = made`},
		{Name: "path", Run: `test "$(pwd -P)" = "$PWD"; folder=$PWD; until test "$folder" = /; do ls -ld "$folder" >/dev/null || exit 1; folder=$(dirname "$folder"); done`},
		{Name: "login", Run: `test "$(cat "$HOME/.codex/auth.json")" = "a login" && test "$(cat ` + quote(p.path(".codex/auth.json")) + `)" = "a login"`},
		{Name: "scripts", Run: `! mkdir "$TSUNE_DIR/scripts/planted" && ! mv "$TSUNE_DIR/scripts" "$TSUNE_DIR/moved"`},
	}
	if result := s.local.Execute(t.Context(), request); result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
}

func warningsAbout(t *testing.T, settings Settings, setting string) []string {
	t.Helper()
	var log bytes.Buffer
	local, err := NewLocal(settings, &log)
	if err != nil {
		t.Fatal(err)
	}
	local.Close()
	var found []string
	for line := range strings.Lines(log.String()) {
		if strings.Contains(line, setting) {
			found = append(found, line)
		}
	}
	return found
}

func TestTheRunnerWarnsThatSandboxReadNamesAProtectedPath(t *testing.T) {
	for _, test := range []struct {
		name string
		read func(t *testing.T, p protectedHome) (read, protected string)
	}{
		{"the folder of Tsune", func(_ *testing.T, p protectedHome) (string, string) { return p.path(".tsune"), p.path(".tsune") }},
		{"a file in it", func(_ *testing.T, p protectedHome) (string, string) {
			return p.path(".tsune/state/jobs.db"), p.path(".tsune")
		}},
		{"a path in it that does not exist", func(_ *testing.T, p protectedHome) (string, string) {
			return p.path(".tsune/new/file"), p.path(".tsune")
		}},
		{"the token file", func(_ *testing.T, p protectedHome) (string, string) {
			return p.path("own/runner.token"), p.path("own/runner.token")
		}},
		{"the file of a credential", func(_ *testing.T, p protectedHome) (string, string) {
			return p.path("own/agent.key"), p.path("own/agent.key")
		}},
		{"the folder of another run", func(_ *testing.T, p protectedHome) (string, string) {
			return p.path("own/data/work/run_other"), p.path("own/data")
		}},
		{"a file below sandbox.deny", func(_ *testing.T, p protectedHome) (string, string) {
			return p.path("own/denied/jobs.db"), p.path("own/denied")
		}},
		{"a link", func(t *testing.T, p protectedHome) (string, string) {
			return p.link(t, p.path("own/denied"), "to-denied"), p.path("own/denied")
		}},
		{"another case", func(t *testing.T, p protectedHome) (string, string) {
			return otherCase(t, p.home, p.path(".tsune")), p.path(".tsune")
		}},
		{"the socket of the SSH agent", func(t *testing.T, p protectedHome) (string, string) {
			socket := p.agent(t)
			return socket, socket
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newProtectedHome(t)
			read, protected := test.read(t, p)
			resolved, err := canonicalPath(read, "")
			if err != nil {
				t.Fatal(err)
			}
			warnings := warningsAbout(t, p.settings(Sandbox{Read: []string{p.path("own/beside"), read}}), "sandbox.read")
			if len(warnings) != 1 || !strings.HasPrefix(warnings[0], "tsune: warning: ") {
				t.Fatalf("warnings = %q, want one", warnings)
			}
			if !strings.Contains(warnings[0], protected) || !strings.Contains(warnings[0], read) && !strings.Contains(warnings[0], resolved) {
				t.Errorf("warning %q does not name %s and %s", warnings[0], read, protected)
			}
		})
	}
}

func TestAFolderAroundAProtectedPathGivesNoWarning(t *testing.T) {
	p := newProtectedHome(t)
	p.write(t, ".tsune-cache/file", "")
	socket := p.agent(t)
	settings := p.settings(Sandbox{Read: []string{p.home, p.path("own"), p.path("own/beside"), p.path(".tsune-cache"), filepath.Dir(socket)}})
	if warnings := warningsAbout(t, settings, "sandbox.read"); len(warnings) != 0 {
		t.Errorf("warnings = %q, want none", warnings)
	}
	settings.Sandbox = Sandbox{Read: []string{p.path(".tsune")}}
	if warnings := warningsAbout(t, settings, "sandbox.read"); len(warnings) != 0 {
		t.Errorf("without the sandbox, warnings = %q, want none", warnings)
	}
}
