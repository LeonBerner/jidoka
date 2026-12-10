package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestPrepareGivesTheRunItsOwnTemporaryDirectoryAndShim(t *testing.T) {
	root := canonical(t, t.TempDir())
	sandbox := &Sandbox{backend: &seatbelt, home: canonical(t, t.TempDir()), read: []string{"/usr"}, write: []string{"/extra"}, deny: []string{"/denied"}}
	policy, environment, err := sandbox.Prepare(root, nil, []string{"PATH=/usr/bin:/bin", "TMPDIR=/var/folders/runner", "KEEP=1"})
	if err != nil {
		t.Fatal(err)
	}
	temporary := filepath.Join(root, "tmp")
	want := []string{
		"KEEP=1",
		"CLAUDE_CODE_TMPDIR=" + temporary,
		"PATH=" + filepath.Join(root, "bin") + ":/usr/bin:/bin",
		"TMPDIR=" + temporary,
		"xcrun_db=" + filepath.Join(temporary, "xcrun_db"),
	}
	if !slices.Equal(environment, want) {
		t.Fatalf("environment = %q, want %q", environment, want)
	}
	if info, err := os.Stat(temporary); err != nil || !info.IsDir() {
		t.Fatalf("temporary directory: %v", err)
	}
	if shim, err := os.ReadFile(filepath.Join(root, "bin", "mktemp")); err != nil || string(shim) != string(mktempShim) {
		t.Fatalf("mktemp shim: %v", err)
	}
	if !slices.Equal(policy.Write, []string{root, "/extra"}) || !slices.Equal(policy.Deny, []string{"/denied"}) || !slices.Contains(policy.Read, "/usr") || !strings.HasPrefix(policy.Tag, "jidoka-") {
		t.Fatalf("policy = %+v", policy)
	}
}

func TestReadableAddsPathEntriesAndInstallRootsButNeverHome(t *testing.T) {
	base := canonical(t, t.TempDir())
	home := filepath.Join(base, "home")
	root := filepath.Join(base, "data", "work", "run")
	tools := filepath.Join(home, ".local", "bin")
	install := filepath.Join(base, "apps", "tool", "1.0")
	script := filepath.Join(base, "apps", "script")
	system := filepath.Join(base, "system")
	for _, directory := range []string{tools, root, filepath.Join(install, "bin"), script, filepath.Join(system, "bin")} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, link := range []struct{ target, name string }{
		{filepath.Join(install, "bin", "tool"), filepath.Join(tools, "tool")},
		{filepath.Join(script, "run.js"), filepath.Join(tools, "script")},
		{filepath.Join(home, "secret"), filepath.Join(tools, "home-file")},
		{filepath.Join(home, ".local", "bin", "elsewhere"), filepath.Join(base, "linked-from-an-ancestor")},
	} {
		if err := os.WriteFile(link.target, nil, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(link.target, link.name); err != nil {
			t.Fatal(err)
		}
	}
	sandbox := &Sandbox{home: home, read: []string{"/usr", "/usr/lib", system}}
	path := []string{tools, home, base, "/", "relative", filepath.Join(base, "missing"), filepath.Join(base, "data"), filepath.Join(system, "bin")}
	got := sandbox.readable(root, path)
	want := []string{filepath.Join(base, "apps", "script"), install, tools, system, "/usr"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("readable = %q, want %q", got, want)
	}
}

// A PATH entry never exposes the runner's own token or data, such as the
// directory the jidoka binary sits in beside its .jidoka state.
func TestReadableNeverExposesTheRunnersTokenOrData(t *testing.T) {
	base := canonical(t, t.TempDir())
	project := filepath.Join(base, "project")
	token := filepath.Join(project, ".jidoka", "runner.token")
	data := filepath.Join(base, "var", "jidoka")
	tools := filepath.Join(base, "tools")
	for _, directory := range []string{filepath.Dir(token), data, tools} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	sandbox := &Sandbox{home: filepath.Join(base, "home"), protect: []string{token, data}}
	got := sandbox.readable(filepath.Join(data, "work", "run"), []string{project, filepath.Join(project, ".jidoka"), filepath.Join(base, "var"), tools})
	if !slices.Equal(got, []string{tools}) {
		t.Fatalf("readable = %q, want only %q", got, tools)
	}
}

// bwrap runs as the steps' user, and cannot mount a path that user cannot
// reach, so a step user's sandbox leaves such a path out. The owner's bits
// decide for the owner, even where the bits for others would let it through.
func TestReadableLeavesOutWhatTheStepUserCannotReach(t *testing.T) {
	base := canonical(t, t.TempDir())
	open, closed := filepath.Join(base, "open", "tools"), filepath.Join(base, "closed", "tools")
	for _, directory := range []string{open, closed} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Dir(closed), 0o611); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Dir(closed), 0o755) })
	owner := &syscall.Credential{Uid: uint32(os.Getuid()), Gid: uint32(os.Getgid())}
	sandbox := &Sandbox{home: filepath.Join(base, "home"), read: []string{open, closed}, user: owner}
	if got := sandbox.readable(filepath.Join(base, "run"), nil); !slices.Equal(got, []string{open}) {
		t.Fatalf("readable = %q, want only %q", got, open)
	}
	sandbox.user = nil
	if got := sandbox.readable(filepath.Join(base, "run"), nil); !slices.Equal(got, []string{closed, open}) {
		t.Fatalf("readable for the runner's own user = %q, want both", got)
	}
}

// hostilePaths would change a profile or a command line were they pasted
// into one.
var hostilePaths = []string{
	`/x") (allow default) ("`,
	"/x\n(allow default)\n",
	`/x)))(allow file-write* (subpath "/"))`,
	`/x" "y`,
	"/x --bind / /",
	"/x; rm -rf /",
}

func canonical(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}
