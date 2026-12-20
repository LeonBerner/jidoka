package agentrunner

import (
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/sandbox"
)

// sandboxDenial is how a step's tools report a path bubblewrap hides or
// mounts read-only: as missing, or as on a read-only file system.
var sandboxDenial = regexp.MustCompile(`No such file or directory|Directory nonexistent|Read-only file system`)

// requireSandbox skips a test where bubblewrap cannot sandbox steps. Two
// examples are a host without it and a host that keeps unprivileged users out
// of user namespaces.
func requireSandbox(t *testing.T) {
	t.Helper()
	if _, err := sandbox.New(sandbox.Options{Home: t.TempDir()}); err != nil {
		t.Skipf("bubblewrap cannot sandbox steps here: %v", err)
	}
}

func TestSandboxRefusesToStartWithoutBubblewrap(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := NewLocal(config.Runner{DataDirectory: t.TempDir(), Sandbox: config.Sandbox{Enabled: true}}, io.Discard)
	if err == nil {
		t.Fatal("the runner started without bwrap")
	}
	for _, want := range []string{"bwrap is not on PATH", "bubblewrap package", "sandbox.enabled: false"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("message %q lacks %q", err, want)
		}
	}
}
