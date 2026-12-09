//go:build darwin || linux

package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A step can read but not change, move or replace the run's read-only paths,
// such as the factory's scripts, nor the sandbox's own shims, nor make a
// read-only path that did not exist, and it can still write the rest of its
// run.
func TestStepsCannotChangeReadOnlyPaths(t *testing.T) {
	root := shortTempDir(t)
	scripts := filepath.Join(root, "control", "scripts")
	if err := os.MkdirAll(scripts, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scripts, "merge-gate.sh"), []byte("judge\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	sandbox, err := New(Options{Home: t.TempDir()})
	if err != nil {
		t.Skipf("no sandbox here: %v", err)
	}
	agents := filepath.Join(root, "control", "agents")
	policy, environment, err := sandbox.Prepare(root, []string{scripts, agents}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	step := func(script string) error {
		args := policy.Wrap([]string{"/bin/sh", "-c", script})
		command := exec.Command(args[0], args[1:]...)
		command.Env, command.Dir = environment, root
		return command.Run()
	}
	for _, script := range []string{
		`echo approve > control/scripts/merge-gate.sh`,
		`rm control/scripts/merge-gate.sh`,
		`echo planted > control/scripts/jidoka`,
		`mv control/scripts control/old`,
		`mv control control.old && mkdir -p control/scripts && echo planted > control/scripts/merge-gate.sh`,
		`echo planted > bin/jidoka`,
		`echo planted > bin/mktemp`,
		`mkdir -p control/agents && echo planted > control/agents/reviewer.md`,
		`rmdir control/agents && mkdir control/agents && echo planted > control/agents/reviewer.md`,
	} {
		_ = step(script)
	}
	if body, err := os.ReadFile(filepath.Join(scripts, "merge-gate.sh")); err != nil || string(body) != "judge\n" {
		t.Fatalf("merge-gate.sh = %q, %v", body, err)
	}
	for _, planted := range []string{"control/scripts/jidoka", "bin/jidoka", "control/agents/reviewer.md"} {
		if _, err := os.Stat(filepath.Join(root, planted)); err == nil {
			t.Fatalf("a step planted %s", planted)
		}
	}
	for name, shim := range sandbox.backend.shims {
		if body, _ := os.ReadFile(filepath.Join(root, "bin", name)); string(body) != string(shim) {
			t.Fatalf("a step replaced the %s shim", name)
		}
	}
	if err := step(`cat control/scripts/merge-gate.sh >/dev/null && echo done > control/result.md`); err != nil {
		t.Fatalf("a step could not read its scripts or write its control directory: %v", err)
	}
}
