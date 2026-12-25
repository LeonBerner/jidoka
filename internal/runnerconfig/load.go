// Package runnerconfig reads runner.yaml.
package runnerconfig

import (
	"fmt"
	"path/filepath"

	"github.com/LeonBerner/jidoka/internal/agentrunner"
	"github.com/LeonBerner/jidoka/internal/strictyaml"
)

func Load(path string) (agentrunner.Settings, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return agentrunner.Settings{}, fmt.Errorf("resolve runner config: %w", err)
	}
	var settings agentrunner.Settings
	if err := strictyaml.DecodeFile(absolute, &settings); err != nil {
		return agentrunner.Settings{}, err
	}
	return settings.Complete(filepath.Dir(absolute))
}
