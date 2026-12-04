package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWrapPassesEveryPathAsAParameter(t *testing.T) {
	policy := Policy{Read: []string{"/r0", "/r1"}, Write: []string{"/w0"}, Deny: []string{"/d0"}}
	args := policy.Wrap([]string{"/bin/sh", "-e", "-c", "echo hi"})
	if args[0] != Executable || args[1] != "-p" {
		t.Fatalf("args = %q", args)
	}
	want := []string{"-D", "READ_0=/r0", "-D", "READ_1=/r1", "-D", "WRITE_0=/w0", "-D", "DENY_0=/d0", "--", "/bin/sh", "-e", "-c", "echo hi"}
	if !slices.Equal(args[3:], want) {
		t.Fatalf("args after the profile = %q, want %q", args[3:], want)
	}
	profile := args[2]
	for _, rule := range []string{
		"(allow file-read*\n  (subpath (param \"READ_0\"))\n  (subpath (param \"READ_1\")))",
		"(allow file-read* file-write*\n  (subpath (param \"WRITE_0\")))",
		"(deny file-read* file-write* network-outbound\n  (subpath (param \"DENY_0\")))",
	} {
		if !strings.Contains(profile, rule) {
			t.Fatalf("profile lacks %q:\n%s", rule, profile)
		}
	}
	if !strings.HasSuffix(profile, "(param \"DENY_0\")))\n") {
		t.Fatal("the denials must be the last rules, so they win")
	}
}

func TestHostilePathsCannotChangeTheProfile(t *testing.T) {
	plain := Policy{Read: []string{"/a"}, Write: []string{"/b"}, Deny: []string{"/c"}}
	hostile := []string{
		`/x") (allow default) ("`,
		"/x\n(allow default)\n",
		`/x)))(allow file-write* (subpath "/"))`,
		`/x" "y`,
	}
	for _, path := range hostile {
		policy := Policy{Read: []string{path}, Write: []string{path}, Deny: []string{path}}
		args := policy.Wrap([]string{"true"})
		if args[2] != plain.Wrap([]string{"true"})[2] {
			t.Fatalf("path %q changed the profile:\n%s", path, args[2])
		}
		for _, param := range []string{"READ_0=", "WRITE_0=", "DENY_0="} {
			if !slices.Contains(args, param+path) {
				t.Fatalf("path %q is not passed whole as %s: %q", path, param, args)
			}
		}
	}
}

func TestEmptyListsAddNoRule(t *testing.T) {
	profile := Policy{}.Wrap([]string{"true"})[2]
	if profile != baseProfile {
		t.Fatalf("an empty policy changed the base profile:\n%s", profile)
	}
	for _, rule := range []string{"(allow default)", "(allow file-read*)", "(allow file-write*"} {
		if strings.Contains(profile, rule) {
			t.Fatalf("profile allows too much with %q", rule)
		}
	}
	if !strings.Contains(profile, "(deny default)") {
		t.Fatal("the profile must deny by default")
	}
}

func TestPrepareGivesTheRunItsOwnTemporaryDirectoryAndShim(t *testing.T) {
	root := canonical(t, t.TempDir())
	seatbelt := &Seatbelt{home: canonical(t, t.TempDir()), read: []string{"/usr"}, write: []string{"/extra"}, deny: []string{"/denied"}}
	policy, environment, err := seatbelt.Prepare(root, []string{"PATH=/usr/bin:/bin", "TMPDIR=/var/folders/runner", "KEEP=1"})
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
	if !slices.Equal(policy.Write, []string{root, "/extra"}) || !slices.Equal(policy.Deny, []string{"/denied"}) || !slices.Contains(policy.Read, "/usr") {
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
	seatbelt := &Seatbelt{home: home, read: []string{"/usr", "/usr/lib", system}}
	path := []string{tools, home, base, "/", "relative", filepath.Join(base, "missing"), filepath.Join(base, "data"), filepath.Join(system, "bin")}
	got := seatbelt.readable(root, path)
	want := []string{filepath.Join(base, "apps", "script"), install, tools, system, "/usr"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("readable = %q, want %q", got, want)
	}
}

func canonical(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func TestWrapGrantsWritePrefixesBeforeTheDenials(t *testing.T) {
	policy := Policy{Write: []string{"/w0"}, WritePrefix: []string{"/home/.claude"}, Deny: []string{"/d0"}}
	args := policy.Wrap([]string{"true"})
	if want := []string{"-D", "WRITE_0=/w0", "-D", "WRITE_PREFIX_0=/home/.claude", "-D", "DENY_0=/d0", "--", "true"}; !slices.Equal(args[3:], want) {
		t.Fatalf("args after the profile = %q, want %q", args[3:], want)
	}
	rule := "(allow file-read* file-write*\n  (prefix (param \"WRITE_PREFIX_0\")))"
	profile := args[2]
	if !strings.Contains(profile, rule) || strings.Index(profile, rule) > strings.Index(profile, "DENY_0") {
		t.Fatalf("profile lacks %q before the denials:\n%s", rule, profile)
	}
}

func TestLoginPathsCoverEachHarnessLoginAndTheKeychains(t *testing.T) {
	base := canonical(t, t.TempDir())
	home := filepath.Join(base, "home")
	dotfiles := filepath.Join(base, "dotfiles", "codex")
	for _, directory := range []string{home, dotfiles} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// A login directory kept elsewhere is granted where it really is. One
	// that leads to the home, or above it, opens nothing more.
	if err := os.Symlink(dotfiles, filepath.Join(home, ".codex")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(base, filepath.Join(home, ".pi")); err != nil {
		t.Fatal(err)
	}
	got := loginPaths(home, loginDirectories)
	want := []string{
		filepath.Join(home, ".codex"), dotfiles,
		filepath.Join(home, ".gemini"),
		filepath.Join(home, ".pi"),
		filepath.Join(home, "Library", "Keychains"),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("login directories = %q, want %q", got, want)
	}
	if got := loginPaths(home, loginPrefixes); !slices.Equal(got, []string{filepath.Join(home, ".claude")}) {
		t.Fatalf("login prefixes = %q", got)
	}
}

func TestPrepareGrantsTheWritePrefixes(t *testing.T) {
	root := canonical(t, t.TempDir())
	seatbelt := &Seatbelt{home: "/home", writePrefix: []string{"/home/.claude"}}
	policy, _, err := seatbelt.Prepare(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(policy.WritePrefix, []string{"/home/.claude"}) {
		t.Fatalf("write prefixes = %q", policy.WritePrefix)
	}
}
