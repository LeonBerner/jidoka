package agentrunner

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestARexHostRefusesARunWithoutTheSandbox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runner.yaml")
	if err := os.WriteFile(path, []byte("control_plane: http://unused.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newRexHostRunner(path, t.TempDir(), nil, io.Discard); err == nil || !strings.Contains(err.Error(), "sandbox.enabled: true") {
		t.Errorf("error = %v", err)
	}
}
