//go:build darwin

package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMktempShimHonoursTMPDIR(t *testing.T) {
	shim := filepath.Join(t.TempDir(), "mktemp")
	if err := os.WriteFile(shim, mktempShim, 0o700); err != nil {
		t.Fatal(err)
	}
	temporary := filepath.Join(t.TempDir(), "tmp")
	working := t.TempDir()
	if err := os.Mkdir(temporary, 0o700); err != nil {
		t.Fatal(err)
	}
	mktemp := func(args ...string) string {
		t.Helper()
		command := exec.Command(shim, args...)
		command.Dir = working
		command.Env = append(os.Environ(), "TMPDIR="+temporary)
		output, err := command.Output()
		if err != nil {
			t.Fatalf("mktemp %q: %v", args, err)
		}
		return strings.TrimSpace(string(output))
	}
	for _, args := range [][]string{{}, {"-d"}, {"-q"}, {"-t", "prefix"}, {"-dt", "prefix"}, {"-tprefix"}} {
		if path := mktemp(args...); filepath.Dir(path) != temporary {
			t.Errorf("mktemp %q = %s, want it in %s", args, path, temporary)
		}
	}
	// A template or a directory of the caller's own is left alone.
	other := t.TempDir()
	for _, test := range []struct {
		args []string
		dir  string
	}{
		{[]string{"name.XXXX"}, "."},
		{[]string{"-d", "--", "name.XXXX"}, "."},
		{[]string{filepath.Join(other, "name.XXXX")}, other},
		{[]string{"-p", other}, other},
		{[]string{"-dp", other}, other},
	} {
		if path := mktemp(test.args...); filepath.Dir(path) != test.dir {
			t.Errorf("mktemp %q = %s, want it in %s", test.args, path, test.dir)
		}
	}
}
