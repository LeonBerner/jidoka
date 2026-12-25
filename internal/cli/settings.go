package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/LeonBerner/jidoka/internal/agentrunner"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runnerconfig"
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
		return "", fmt.Errorf("no %s in %s. Run Jidoka from the directory that holds its configuration, create one there with jidoka init, or pass --config", name, filepath.Dir(path))
	}
	return path, nil
}
