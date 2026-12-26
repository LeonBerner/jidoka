// Package runnerconfig reads runner.yaml.
package runnerconfig

import (
	"fmt"
	"path/filepath"

	"github.com/LeonBerner/tsune/internal/agentrunner"
	"github.com/LeonBerner/tsune/internal/strictyaml"
)

func Load(path string) (agentrunner.Settings, error) { return load(path, strictyaml.DecodeFile) }

// LoadOptional gives the defaults when the file does not exist.
func LoadOptional(path string) (agentrunner.Settings, error) {
	return load(path, strictyaml.DecodeOptionalFile)
}

func load(path string, decode func(path string, target any) error) (agentrunner.Settings, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return agentrunner.Settings{}, fmt.Errorf("resolve runner config: %w", err)
	}
	var settings agentrunner.Settings
	if err := decode(absolute, &settings); err != nil {
		return agentrunner.Settings{}, err
	}
	return settings.Complete(filepath.Dir(absolute))
}
