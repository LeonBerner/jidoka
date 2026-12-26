//go:build darwin || linux

package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestFollowNamesTheEndOfAPathThatDoesNotExistAndEachLink(t *testing.T) {
	base := canonical(t, t.TempDir())
	for _, folder := range []string{"real", "links"} {
		if err := os.Mkdir(filepath.Join(base, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	first, second := filepath.Join(base, "links", "first"), filepath.Join(base, "links", "second")
	linkTo(t, "second/below", first)
	linkTo(t, "../real/later", second)
	resolved, links, err := Follow(filepath.Join(first, "file"))
	if want := filepath.Join(base, "real", "later", "below", "file"); err != nil || resolved != want || !slices.Equal(links, []string{first, second}) {
		t.Fatalf("resolved = %q, links = %q, %v; want %q", resolved, links, err, want)
	}
	loop := filepath.Join(base, "loop")
	linkTo(t, loop, loop)
	if _, _, err := Follow(loop); !errors.Is(err, syscall.ELOOP) {
		t.Fatalf("a loop gives %v", err)
	}
}

func TestBubblewrapMountsNoPathThatNowLeadsElsewhere(t *testing.T) {
	base := canonical(t, t.TempDir())
	state, read, write := filepath.Join(base, "state"), filepath.Join(base, "read"), filepath.Join(base, "write")
	below := filepath.Join(read, "below")
	writeFiles(t, map[string]string{filepath.Join(state, "below", "file"): "", filepath.Join(below, "file"): "", filepath.Join(write, "file"): ""})
	sandbox := onBubblewrap(t, Options{Read: []string{below}, Write: []string{write}, Protect: []string{state}})
	for _, folder := range []string{read, write} {
		if err := os.Rename(folder, folder+".old"); err != nil {
			t.Fatal(err)
		}
		linkTo(t, state, folder)
	}
	seen := bubblewrapMounts(t, sandbox, t.TempDir())
	for _, path := range []string{filepath.Join(below, "file"), filepath.Join(write, "below", "file")} {
		if file, _ := seen.lastOver(path); file != "" {
			t.Errorf("a step sees %s at %s", file, path)
		}
	}
}

func TestBubblewrapHidesTheFolderThatTheStepUserCannotPass(t *testing.T) {
	token := filepath.Join(canonical(t, t.TempDir()), "closed", "state", "token")
	writeFiles(t, map[string]string{token: ""})
	other := &syscall.Credential{Uid: uint32(os.Getuid()) + 1, Gid: uint32(os.Getgid()) + 1}
	closed := closedAbove(token, other)
	if closed == "" || !within(filepath.Dir(filepath.Dir(token)), closed) {
		t.Fatalf("the user can pass %q", closed)
	}
	policy := Policy{Read: []string{"/"}, Protect: []string{token}, user: other}
	options, _ := bwrapOptions(t, bubblewrapCommand(bwrap, policy, []string{"true"}))
	if position(options, "--tmpfs", closed) < 0 {
		t.Fatalf("options = %q", options)
	}
	policy.user = nil
	if options, _ := bwrapOptions(t, bubblewrapCommand(bwrap, policy, []string{"true"})); position(options, "--ro-bind", "/dev/null", token) < 0 {
		t.Fatalf("options for the user of the runner = %q", options)
	}
}

func TestAPathInAProtectedFolderIsNotReadable(t *testing.T) {
	base := canonical(t, t.TempDir())
	state, tools := filepath.Join(base, "state"), filepath.Join(base, "state", "bin")
	writeFiles(t, map[string]string{filepath.Join(tools, "tool"): ""})
	sandbox := onBubblewrap(t, Options{Read: []string{state}, Protect: []string{state}})
	for _, path := range sandbox.readable(t.TempDir(), []string{tools}) {
		if within(path, state) {
			t.Errorf("a step can read %s", path)
		}
	}
}

func TestTheHintOffersNoSettingForAProtectedPath(t *testing.T) {
	policy := Policy{Tag: "tsune-tag", Kept: []string{"/home/me/.local"}, Uncloned: []string{"/home/me"}, Protect: []string{"/home/me/.tsune"}, Held: []string{"/private/tmp/agent"}, Deny: []string{"/home/me/.docker"}}
	const cannot = "The runner protects these paths, so no setting opens them.\n"
	for _, test := range []struct {
		denied []string
		want   string
	}{
		{[]string{"file-read-data /home/me/.tsune/state/jobs.db", "file-write-create /private/tmp/agent", "network-outbound /home/me/.docker/run/docker.sock"}, cannot},
		{[]string{"file-clone /home/me", "file-write-unlink /home/me/.local"}, cannot},
		{[]string{"file-read-data /home/me", "file-read-data /home/me/.local"}, "Allow paths with sandbox.read / sandbox.write in runner.yaml.\n"},
		{[]string{"file-read-data /home/me/.tsune/state/jobs.db", "file-read-data /home/me/.npmrc"}, "Allow paths with sandbox.read / sandbox.write in runner.yaml. No setting opens a protected path.\n"},
		{[]string{"file-write-create /private/tmp/agent/file"}, "Allow paths with sandbox.read / sandbox.write in runner.yaml.\n"},
	} {
		var messages []string
		for _, denied := range test.denied {
			messages = append(messages, "Sandbox: cat(1) deny(1) "+denied+"\ntsune-tag")
		}
		fakeLog(t, true, messages...)
		if got := watchUnifiedLog(policy)(true); !strings.HasSuffix(got, ")\n"+test.want) {
			t.Errorf("%q gives:\n%s", test.denied, got)
		}
	}
}

func TestBubblewrapMountsOnlyTheOuterOfTwoWritableFolders(t *testing.T) {
	outer := canonical(t, t.TempDir())
	inner := filepath.Join(outer, "folder", "inner")
	writeFiles(t, map[string]string{filepath.Join(inner, "file"): ""})
	seen := bubblewrapMounts(t, onBubblewrap(t, Options{Write: []string{inner, outer}}), t.TempDir())
	if position(seen, "--bind-try", outer, outer) < 0 || position(seen, "--bind-try", inner, inner) >= 0 {
		t.Fatalf("mounts = %q", seen)
	}
}

func TestAnotherNameOfAProtectedFileIsProtectedToo(t *testing.T) {
	base := canonical(t, t.TempDir())
	token, other := filepath.Join(base, "token"), filepath.Join(base, "other")
	writeFiles(t, map[string]string{token: ""})
	if err := os.Link(token, other); err != nil {
		t.Fatal(err)
	}
	options := Options{Read: []string{other}, Protect: []string{token}}
	if options.Conflict(other) == "" {
		t.Error("a step can write it")
	}
	if closed := options.ClosedReads(); !slices.Equal(closed, []ClosedRead{{Path: other, Protected: token}}) {
		t.Errorf("closed = %q", closed)
	}
}

func TestBubblewrapHoldsTheFoldersAboveAContainerEngine(t *testing.T) {
	home := canonical(t, t.TempDir())
	local, share := filepath.Join(home, ".local"), filepath.Join(home, ".local", "share")
	engine := filepath.Join(share, "containers")
	writeFiles(t, map[string]string{filepath.Join(engine, "auth.json"): "", filepath.Join(share, "tool", "file"): ""})
	sandbox, err := newOn(bubblewrap, bwrap, Options{Home: home, Write: []string{local}})
	if err != nil {
		t.Fatal(err)
	}
	seen := bubblewrapMounts(t, sandbox, t.TempDir())
	mounted, hidden := position(seen, "--bind", share, share), position(seen, "--tmpfs", engine)
	if mounted < 0 || hidden < mounted {
		t.Errorf("the folder has mount %d and the engine is hidden by mount %d in %q", mounted, hidden, seen)
	}
	if file, writable := seen.lastOver(filepath.Join(share, "tool", "file")); file == "" || !writable {
		t.Errorf("a step lost the rest of the folder: %q, %v", file, writable)
	}
	for _, option := range seen {
		if strings.HasPrefix(option[0], "--bind") && !within(option[1], local) && option[1] != "/dev/null" && within(option[1], home) {
			t.Errorf("a mount opens %s", option[1])
		}
	}
}

func TestBubblewrapHoldsNoFolderForAContainerEngineThatIsNotThere(t *testing.T) {
	home := canonical(t, t.TempDir())
	local, share := filepath.Join(home, ".local"), filepath.Join(home, ".local", "share")
	writeFiles(t, map[string]string{filepath.Join(share, "tool", "file"): ""})
	sandbox, err := newOn(bubblewrap, bwrap, Options{Home: home, Write: []string{local}})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if seen := bubblewrapMounts(t, sandbox, root); position(seen, "--bind", share, share) >= 0 {
		t.Errorf("a step cannot rename a file out of %s: %q", share, seen)
	}
	writeFiles(t, map[string]string{filepath.Join(share, "containers", "auth.json"): ""})
	if seen := bubblewrapMounts(t, sandbox, root); position(seen, "--bind", share, share) < 0 {
		t.Errorf("a step can move an engine that is there now: %q", seen)
	}
}
