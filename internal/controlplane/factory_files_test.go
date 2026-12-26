package controlplane_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/factory"
)

// factoryFiles is the folder of a host, with config.yaml beside the factory.
type factoryFiles string

func newFactoryFiles(t *testing.T) factoryFiles {
	t.Helper()
	files := factoryFiles(t.TempDir())
	files.configure(t, "server:\n  listen: 127.0.0.1:0\n  factory: factory\n  default_pipeline: default\ngithub:\n  handle: "+planetest.Handle+"\n  repositories:\n    - "+planetest.Repository+"\n")
	files.write(t, "pipelines/default.yaml", "description: Default\nsteps:\n  - name: work\n    run: true\n")
	return files
}

func (f factoryFiles) configure(t *testing.T, content string) {
	t.Helper()
	put(t, filepath.Join(string(f), "config.yaml"), content)
}

func (f factoryFiles) path(name string) string {
	return filepath.Join(string(f), "factory", filepath.FromSlash(name))
}

func (f factoryFiles) write(t *testing.T, name, content string) {
	t.Helper()
	put(t, f.path(name), content)
}

func (f factoryFiles) remove(t *testing.T, name string) {
	t.Helper()
	if err := os.Remove(f.path(name)); err != nil {
		t.Fatal(err)
	}
}

func (f factoryFiles) start(t *testing.T, options planetest.Options) *planetest.Plane {
	t.Helper()
	settings, err := config.LoadConfig(filepath.Join(string(f), "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if options.Factory, err = factory.LoadFor(settings.Server.FactoryFolder(), settings.Server.EffectiveDefaultPipeline(), settings.Repositories()); err != nil {
		t.Fatal(err)
	}
	options.Config = func(c *config.Config) { *c = settings }
	return planetest.Start(t, options)
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
