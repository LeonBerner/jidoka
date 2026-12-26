//go:build darwin || linux

package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, bodies map[string]string) {
	t.Helper()
	for path, body := range bodies {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func linkTo(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

func outputOf(t *testing.T, policy Policy, environment []string, script string) string {
	t.Helper()
	args := policy.Wrap([]string{"/bin/sh", "-c", script})
	command := exec.Command(args[0], args[1:]...)
	command.Env = environment
	output, err := command.CombinedOutput()
	if _, ended := err.(*exec.ExitError); err != nil && !ended {
		t.Fatal(err)
	}
	return string(output)
}

func TestAProtectedPathThatNoFileHasYetIsClosedOnceItExists(t *testing.T) {
	for name, protected := range map[string]func(base string) string{
		"named directly":     func(base string) string { return filepath.Join(base, "open", "state") },
		"named below a link": func(base string) string { return filepath.Join(base, "link", "state") },
	} {
		t.Run(name, func(t *testing.T) {
			base := canonical(t, t.TempDir())
			open := filepath.Join(base, "open")
			writeFiles(t, map[string]string{filepath.Join(open, "beside"): "beside\n"})
			linkTo(t, open, filepath.Join(base, "link"))
			sandbox, err := New(Options{Home: t.TempDir(), Read: []string{open}, Protect: []string{protected(base)}})
			if err != nil {
				t.Skipf("no sandbox here: %v", err)
			}
			writeFiles(t, map[string]string{filepath.Join(open, "state", "jobs.db"): "secret\n"})
			policy, environment, err := sandbox.Prepare(t.TempDir(), nil, os.Environ())
			if err != nil {
				t.Fatal(err)
			}
			output := outputOf(t, policy, environment, "cat "+filepath.Join(open, "beside")+" "+filepath.Join(open, "state", "jobs.db"))
			if !strings.Contains(output, "beside\n") || strings.Contains(output, "secret") {
				t.Fatalf("a step read %q, want only the file beside the protected folder", output)
			}
		})
	}
}

type mounts [][]string

func bubblewrapMounts(t *testing.T, sandbox *Sandbox, root string, readOnly ...string) mounts {
	t.Helper()
	policy, _, err := sandbox.Prepare(root, readOnly, []string{"PATH=/usr/bin:/bin"})
	if err != nil {
		t.Fatal(err)
	}
	options, _ := bwrapOptions(t, policy.Wrap([]string{"true"}))
	return options
}

func (m mounts) lastOver(path string) (file string, writable bool) {
	for _, option := range m {
		target := option[len(option)-1]
		if option[0] == "--symlink" || option[0] == "--remount-ro" || !filepath.IsAbs(target) || !within(path, target) {
			continue
		}
		if !strings.Contains(option[0], "bind") {
			file, writable = "", false
			continue
		}
		source, err := filepath.EvalSymlinks(option[1])
		if err != nil {
			continue
		}
		file, writable = filepath.Join(source, strings.TrimPrefix(path, target)), strings.HasPrefix(option[0], "--bind")
	}
	return file, writable
}

func onBubblewrap(t *testing.T, options Options) *Sandbox {
	t.Helper()
	options.Home = t.TempDir()
	sandbox, err := newOn(bubblewrap, bwrap, options)
	if err != nil {
		t.Fatal(err)
	}
	return sandbox
}

func TestBubblewrapOpensOnlyTheRunBelowAProtectedFolder(t *testing.T) {
	open := filepath.Join(canonical(t, t.TempDir()), "open")
	state := filepath.Join(open, "state")
	work := filepath.Join(state, "runner", "work")
	run := filepath.Join(work, "run")
	scripts := filepath.Join(run, "control", "scripts")
	hidden := []string{filepath.Join(state, "jobs.db"), filepath.Join(state, "runner", "file"), filepath.Join(work, "other", "file")}
	files := map[string]string{filepath.Join(open, "beside"): "", filepath.Join(run, "workspace", "file"): "", filepath.Join(scripts, "merge-gate.sh"): ""}
	for _, path := range hidden {
		files[path] = ""
	}
	writeFiles(t, files)
	seen := bubblewrapMounts(t, onBubblewrap(t, Options{Read: []string{open}, Protect: []string{state}}), run, scripts)

	for _, path := range append(hidden, filepath.Join(state, "jobs.db-wal")) {
		if file, _ := seen.lastOver(path); file != "" {
			t.Errorf("a step sees %s at %s", file, path)
		}
	}
	for path, writable := range map[string]bool{
		filepath.Join(open, "beside"):           false,
		filepath.Join(run, "workspace", "file"): true,
		filepath.Join(scripts, "merge-gate.sh"): false,
	} {
		if file, writes := seen.lastOver(path); file != path || writes != writable {
			t.Errorf("a step sees %q at %s, and can write it: %v; want the file itself, and %v", file, path, writes, writable)
		}
	}
	for _, directory := range []string{run, filepath.Join(run, "control")} {
		if !slices.ContainsFunc(seen, func(option []string) bool { return slices.Equal(option, []string{"--bind", directory, directory}) }) {
			t.Errorf("a step can move %s", directory)
		}
	}
}

func TestBubblewrapHidesAProtectedPathThatExistsWhenTheStepStarts(t *testing.T) {
	open := canonical(t, t.TempDir())
	token, state := filepath.Join(open, "runner.token"), filepath.Join(open, "state")
	sandbox := onBubblewrap(t, Options{Read: []string{open}, Protect: []string{token, state}})
	writeFiles(t, map[string]string{token: "", filepath.Join(state, "jobs.db"): ""})
	seen := bubblewrapMounts(t, sandbox, t.TempDir())
	for _, path := range []string{token, filepath.Join(state, "jobs.db")} {
		if file, _ := seen.lastOver(path); file != "" && file != "/dev/null" {
			t.Errorf("a step sees %s", file)
		}
	}
}

func TestBubblewrapMountsNoFolderThatBecameALinkToAProtectedPath(t *testing.T) {
	base := canonical(t, t.TempDir())
	state, cache := filepath.Join(base, "state"), filepath.Join(base, "cache")
	folder := filepath.Join(cache, "folder")
	writeFiles(t, map[string]string{filepath.Join(state, "jobs.db"): "", filepath.Join(cache, "beside"): "", filepath.Join(folder, "file"): ""})
	sandbox := onBubblewrap(t, Options{Write: []string{cache, folder}, Protect: []string{state}})
	if err := os.Rename(folder, folder+".old"); err != nil {
		t.Fatal(err)
	}
	linkTo(t, state, folder)
	seen := bubblewrapMounts(t, sandbox, t.TempDir())
	if file, _ := seen.lastOver(filepath.Join(folder, "jobs.db")); file == filepath.Join(state, "jobs.db") {
		t.Errorf("a step sees %s", file)
	}
	if file, writable := seen.lastOver(filepath.Join(cache, "beside")); file != filepath.Join(cache, "beside") || !writable {
		t.Errorf("a step lost its own folder: %q, %v", file, writable)
	}
}

func TestBubblewrapHidesTheSSHAgentAndHoldsTheFoldersAboveIt(t *testing.T) {
	base := canonical(t, t.TempDir())
	open := filepath.Join(base, "tmp")
	folder := filepath.Join(open, "agents", "launchd.AbCd")
	socket := filepath.Join(folder, "Listeners")
	writeFiles(t, map[string]string{socket: "", filepath.Join(folder, "beside"): "", filepath.Join(open, "file"): ""})
	seen := bubblewrapMounts(t, onBubblewrap(t, Options{Write: []string{open}, Agent: socket}), t.TempDir())
	if file, writable := seen.lastOver(socket); file == socket || writable {
		t.Errorf("a step sees %q at the socket, and can write it: %v", file, writable)
	}
	for _, directory := range []string{folder, filepath.Dir(folder), open} {
		if !slices.ContainsFunc(seen, func(option []string) bool { return option[len(option)-1] == directory }) {
			t.Errorf("a step can move %s", directory)
		}
	}
	for _, path := range []string{filepath.Join(folder, "beside"), filepath.Join(open, "file")} {
		if file, writable := seen.lastOver(path); file != path || !writable {
			t.Errorf("a step lost %s: %q, %v", path, file, writable)
		}
	}
}
