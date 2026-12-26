package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/database"
)

const gitignoreFile = ".gitignore"

func statePath(configPath, name string) (string, error) {
	path, err := filepath.Abs(cmp.Or(configPath, "config.yaml"))
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), config.StateDir, name), nil
}

func openDatabaseOf(tsuneConfig config.Config) (*database.DB, error) {
	if err := prepareStateFor(tsuneConfig.Path(), tsuneConfig.Server.Database); err != nil {
		return nil, err
	}
	return database.Open(tsuneConfig.Server.Database)
}

func prepareStateFor(configPath string, paths ...string) error {
	state, err := statePath(configPath, "")
	if err != nil {
		return err
	}
	for _, path := range paths {
		if inside, err := filepath.Rel(state, path); err == nil && filepath.IsLocal(inside) {
			if err := os.MkdirAll(state, 0o700); err != nil {
				return err
			}
			return ignoreInGit(state)
		}
	}
	return nil
}

func ignoreInGit(directory string) error {
	path := filepath.Join(directory, gitignoreFile)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("keep %s out of git: %w", directory, err)
	}
	_, err = file.WriteString("*\n")
	if err = errors.Join(err, file.Close()); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func ensureStateDirectory(path, logPrefix string, output io.Writer) error {
	if err := ensureDirectory(path); err != nil {
		return err
	}
	if err := ignoreInGit(path); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("inspect %s: %w", path, err)
	}
	before := info.Mode().Perm()
	// A step user passes through this directory to its run, so the right to pass through stays.
	after := before &^ 0o066
	if before == after {
		return nil
	}
	if err := os.Chmod(path, after); err != nil {
		return fmt.Errorf("make %s private: %w", path, err)
	}
	fmt.Fprintf(output, "%smade %s/ closed to other users, who can only pass through it (mode %o, it was %o)\n", logPrefix, config.StateDir, after, before)
	return nil
}
