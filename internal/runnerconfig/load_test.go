package runnerconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAPathInTheFileStartsAtItsFolder(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "runner.yaml"), []byte("control_plane: http://10.0.0.5:7331\ndata_directory: data\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Dir(directory))
	settings, err := Load(filepath.Join(filepath.Base(directory), "runner.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(here, filepath.Base(directory))
	if settings.DataDirectory != filepath.Join(folder, "data") || settings.TokenFile != filepath.Join(folder, ".jidoka", "runner.token") {
		t.Errorf("data_directory %q and token_file %q, want them in %s", settings.DataDirectory, settings.TokenFile, folder)
	}
}
