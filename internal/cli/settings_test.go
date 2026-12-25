package cli

import (
	"path/filepath"
	"testing"
)

func TestLoadConfigReadsTheCurrentDirectoryByDefault(t *testing.T) {
	directory := t.TempDir()
	t.Chdir(directory)
	writeConfigFile(t, directory, "config.yaml", "github:\n  handle: bot\n")
	loaded, err := loadConfig(&commandOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Path() != filepath.Join(directory, "config.yaml") || loaded.GitHub.Handle != "bot" {
		t.Fatalf("loaded %q with handle %q", loaded.Path(), loaded.GitHub.Handle)
	}
}
