package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/LeonBerner/tsune/internal/agentrunner"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/runnerconfig"
)

func loadConfig(options *commandOptions) (config.Config, error) {
	path, err := settingsPath(options, "config.yaml")
	if err != nil {
		return config.Config{}, err
	}
	return config.LoadConfig(path)
}

func loadRunnerConfig(options *commandOptions) (agentrunner.Settings, error) {
	path, err := settingsPath(options, "runner.yaml")
	if err != nil {
		return agentrunner.Settings{}, err
	}
	return runnerconfig.Load(path)
}

func settingsPath(options *commandOptions, name string) (string, error) {
	if options.configPath != "" {
		return options.configPath, nil
	}
	path, err := filepath.Abs(name)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", name, err)
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return "", noSettingsError{name: name, directory: filepath.Dir(path)}
	}
	return path, nil
}

type noSettingsError struct{ name, directory string }

func (e noSettingsError) Error() string {
	return fmt.Sprintf("no %s in %s. Run Tsune from the directory that holds its configuration, create one there with tsune init, or pass --config", e.name, e.directory)
}
