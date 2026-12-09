package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const bwrap = "/usr/bin/bwrap"

// bwrapOptions splits the options bwrap gets before the command into one
// option and its arguments each, and returns the command after "--".
func bwrapOptions(t *testing.T, args []string) (options [][]string, command []string) {
	t.Helper()
	arity := map[string]int{
		"--unshare-all": 0, "--share-net": 0, "--cap-drop": 1, "--proc": 1, "--dev": 1, "--tmpfs": 1, "--remount-ro": 1,
		"--symlink": 2, "--ro-bind": 2, "--ro-bind-try": 2, "--bind": 2, "--bind-try": 2,
	}
	if args[0] != bwrap {
		t.Fatalf("bwrap is not called by its absolute path: %q", args)
	}
	for index := 1; index < len(args); {
		if args[index] == "--" {
			return options, args[index+1:]
		}
		count, ok := arity[args[index]]
		if !ok || index+count >= len(args) {
			t.Fatalf("unexpected option %q in %q", args[index], args)
		}
		options = append(options, args[index:index+count+1])
		index += count + 1
	}
	t.Fatalf("no -- before the command: %q", args)
	return nil, nil
}

// position is where option first appears in options, or -1.
func position(options [][]string, option ...string) int {
	return slices.IndexFunc(options, func(candidate []string) bool { return slices.Equal(candidate, option) })
}

func TestBubblewrapMountsWritesThenPinsThenReadOnlyPathsThenDenials(t *testing.T) {
	base := canonical(t, t.TempDir())
	read, root := filepath.Join(base, "read"), filepath.Join(base, "run")
	scripts := filepath.Join(root, "control", "scripts")
	token := filepath.Join(read, "runner.token")
	engine := filepath.Join(root, "home", ".docker")
	for _, directory := range []string{read, scripts, engine} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(token, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(read, "missing")
	unmounted := filepath.Join(base, "elsewhere")
	if err := os.WriteFile(unmounted, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	policy := Policy{
		Read:     []string{read},
		Write:    []string{root},
		ReadOnly: []string{scripts},
		Pinned:   []string{root, filepath.Join(root, "control")},
		Deny:     []string{token, engine, missing, unmounted},
	}
	command := []string{"/bin/sh", "-c", "echo hi"}
	options, got := bwrapOptions(t, bubblewrapCommand(bwrap, policy, command))
	if !slices.Equal(got, command) {
		t.Fatalf("command = %q, want %q", got, command)
	}
	order := [][]string{
		{"--unshare-all"}, {"--share-net"}, {"--cap-drop", "ALL"},
		{"--ro-bind-try", read, read},
		{"--bind-try", root, root},
		{"--bind", root, root},
		{"--bind", filepath.Join(root, "control"), filepath.Join(root, "control")},
		{"--ro-bind", scripts, scripts},
		{"--proc", "/proc"}, {"--dev", "/dev"},
		{"--ro-bind", "/dev/null", token},
		{"--tmpfs", engine},
	}
	last := -1
	for _, option := range order {
		at := position(options, option...)
		if at <= last {
			t.Fatalf("%q is missing or out of order in %q", option, options)
		}
		last = at
	}
	if want := []string{"--remount-ro", "/"}; !slices.Equal(options[len(options)-1], want) {
		t.Fatalf("the last option is %q, want %q, so the empty root cannot be written", options[len(options)-1], want)
	}
	for _, path := range []string{missing, unmounted} {
		if slices.ContainsFunc(options, func(option []string) bool { return slices.Contains(option, path) }) {
			t.Fatalf("a denial that is not under a mount, or does not exist, became a mount: %q in %q", path, options)
		}
	}
}

func TestBubblewrapKeepsSystemLinksAsLinks(t *testing.T) {
	base := canonical(t, t.TempDir())
	directory := filepath.Join(base, "usr", "bin")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "bin")
	if err := os.Symlink("usr/bin", link); err != nil {
		t.Fatal(err)
	}
	options, _ := bwrapOptions(t, bubblewrapCommand(bwrap, Policy{Read: []string{link, filepath.Join(base, "usr")}}, []string{"true"}))
	if position(options, "--symlink", "usr/bin", link) < 0 || position(options, "--ro-bind-try", filepath.Join(base, "usr"), filepath.Join(base, "usr")) < 0 {
		t.Fatalf("options = %q", options)
	}
}

func TestHostilePathsStayOneArgumentEach(t *testing.T) {
	for _, path := range hostilePaths {
		args := bubblewrapCommand(bwrap, Policy{Read: []string{path}, Write: []string{path + "w"}}, []string{"true"})
		options, _ := bwrapOptions(t, args)
		if position(options, "--ro-bind-try", path, path) < 0 || position(options, "--bind-try", path+"w", path+"w") < 0 {
			t.Fatalf("path %q is not passed whole: %q", path, args)
		}
	}
}

func TestPrepareOnLinuxAddsNoShimAndMakesMissingReadOnlyPaths(t *testing.T) {
	root := canonical(t, t.TempDir())
	scripts := filepath.Join(root, "control", "scripts")
	sandbox := &Sandbox{backend: &bubblewrap, launcher: bwrap, home: canonical(t, t.TempDir()), read: []string{"/usr"}}
	policy, environment, err := sandbox.Prepare(root, []string{scripts}, []string{"PATH=/usr/bin:/bin", "TMPDIR=/tmp", "KEEP=1"})
	if err != nil {
		t.Fatal(err)
	}
	temporary := filepath.Join(root, "tmp")
	want := []string{"PATH=/usr/bin:/bin", "KEEP=1", "CLAUDE_CODE_TMPDIR=" + temporary, "TMPDIR=" + temporary}
	if !slices.Equal(environment, want) {
		t.Fatalf("environment = %q, want %q", environment, want)
	}
	if _, err := os.Stat(filepath.Join(root, "bin")); !os.IsNotExist(err) {
		t.Fatalf("Linux needs no shims, but %s exists: %v", filepath.Join(root, "bin"), err)
	}
	if info, err := os.Stat(scripts); err != nil || !info.IsDir() {
		t.Fatalf("the missing read-only directory was not made, so a step could make it: %v", err)
	}
	if !slices.Equal(policy.ReadOnly, []string{scripts}) || !slices.Equal(policy.Pinned, []string{root, filepath.Join(root, "control")}) {
		t.Fatalf("policy = %+v", policy)
	}
	if args := policy.Wrap([]string{"true"}); args[0] != bwrap || !strings.HasPrefix(policy.Tag, "jidoka-") {
		t.Fatalf("wrap = %q, tag = %q", args, policy.Tag)
	}
}
