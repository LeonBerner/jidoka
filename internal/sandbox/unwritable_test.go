//go:build darwin || linux

package sandbox

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSandboxWriteOpensNoUnwritablePath(t *testing.T) {
	base := canonical(t, t.TempDir())
	factory, link := filepath.Join(base, "work", "factory"), filepath.Join(base, "links", "factory")
	writeFiles(t, map[string]string{filepath.Join(factory, "pipelines", "default.yaml"): "", filepath.Join(base, "links", "file"): "", filepath.Join(base, "work", "factory-cache", "file"): ""})
	linkTo(t, factory, link)
	for write, wanted := range map[string]bool{
		filepath.Dir(factory): false, factory: false, filepath.Join(factory, "pipelines"): false, link: false, filepath.Dir(link): false,
		factory + "-cache": true,
	} {
		_, err := newOn(bubblewrap, bwrap, Options{Home: t.TempDir(), Write: []string{write}, Unwritable: []string{link}})
		if wanted && err != nil || !wanted && (err == nil || !strings.HasPrefix(err.Error(), "sandbox.write: ") || !strings.HasSuffix(err.Error(), ". Name another folder")) {
			t.Errorf("sandbox.write: [%s] gives %v", write, err)
		}
	}
}

func TestAnUnwritablePathChangesNoMount(t *testing.T) {
	base := canonical(t, t.TempDir())
	work, state, cache, root := filepath.Join(base, "work"), filepath.Join(base, "work", "state"), filepath.Join(base, "cache"), t.TempDir()
	factory := filepath.Join(work, "factory")
	file := filepath.Join(factory, "pipelines", "default.yaml")
	writeFiles(t, map[string]string{file: "", filepath.Join(state, "jobs.db"): "", filepath.Join(cache, "file"): ""})
	options := Options{Read: []string{work}, Write: []string{cache}, Protect: []string{state}}
	before := onBubblewrap(t, options)
	options.Unwritable = []string{factory}
	after := onBubblewrap(t, options)
	after.home, after.deny = before.home, before.deny
	want, got := bubblewrapMounts(t, before, root), bubblewrapMounts(t, after, root)
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("mounts = %q, want %q", got, want)
	}
	if source, writable := got.lastOver(file); source != file || writable {
		t.Errorf("a step sees %q at %s, writable = %t", source, file, writable)
	}
	if len(options.ClosedReads()) != 0 {
		t.Error("an unwritable path is closed")
	}
}

func TestTheMessageNamesTheLinkThatClosesAPath(t *testing.T) {
	base := canonical(t, t.TempDir())
	folder, link := filepath.Join(base, "projects", "folder"), filepath.Join(base, "own", "link")
	writeFiles(t, map[string]string{filepath.Join(folder, "in", "file"): "", filepath.Join(base, "own", "file"): ""})
	linkTo(t, folder, link)
	because := ", which the link " + link + " leads to and which the runner closes to every step"
	for write, want := range map[string]string{
		folder:                      "it names " + folder + because,
		filepath.Dir(folder):        filepath.Dir(folder) + " contains " + folder + because,
		filepath.Join(folder, "in"): filepath.Join(folder, "in") + " is in " + folder + because,
		filepath.Dir(link):          filepath.Dir(link) + " contains " + link + ", which the runner closes to every step",
	} {
		if got := (Options{Protect: []string{link}}).Conflict(write); got != want {
			t.Errorf("sandbox.write: [%s] gives %q, want %q", write, got, want)
		}
	}
}
