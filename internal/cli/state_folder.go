package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/database"
)

const (
	gitignoreFile = ".gitignore"
	hideAll       = "*"
)

var errForeignState = errors.New("so the folder does not belong to Tsune. Choose another folder for the configuration. If this one holds only the state of Tsune, make its .gitignore a file with only the line *")

var errNoFolder = errors.New("there is no folder of Tsune")

func noFolder(path string) error {
	return fmt.Errorf("%w at %s; run tsune start or tsune init to make it, or name a settings file elsewhere with --config", errNoFolder, path)
}

func statePath(configPath, name string) (string, error) {
	path, err := settingsPath(configPath, configFile)
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), config.StateDir, name), nil
}

func openDatabaseOf(tsuneConfig config.Config, log io.Writer) (*database.DB, error) {
	if err := prepareStateFor(tsuneConfig.Path(), 0o700, tsuneConfig.Server.Database); err != nil {
		return nil, err
	}
	db, err := database.Open(tsuneConfig.Server.Database)
	if err == nil && db.Made() {
		fmt.Fprintf(log, "tsune: made a new, empty database at %s\n", tsuneConfig.Server.Database)
	}
	return db, err
}

func prepareStateFor(configPath string, mode fs.FileMode, paths ...string) error {
	state, err := statePath(configPath, "")
	if err != nil {
		return err
	}
	for _, path := range paths {
		if inside, err := filepath.Rel(state, path); err == nil && filepath.IsLocal(inside) {
			err := os.Mkdir(state, mode)
			if errors.Is(err, fs.ErrNotExist) {
				return noFolder(filepath.Dir(state))
			}
			if err != nil && !errors.Is(err, fs.ErrExist) {
				return fmt.Errorf("make the state folder: %w", err)
			}
			return hideFromGit(state)
		}
	}
	return nil
}

func hideFromGit(state string) error {
	hidden, err := checkState(state)
	if hidden || err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(state, gitignoreFile), os.O_WRONLY|os.O_CREATE|syscall.O_NOFOLLOW, 0o644)
	if err == nil {
		_, err = file.WriteString(hideAll + "\n")
		err = errors.Join(err, file.Chmod(0o644), file.Sync(), file.Close())
	}
	if err != nil {
		return fmt.Errorf("cannot keep %s out of git: %w", state, err)
	}
	return nil
}

func checkState(state string) (hidden bool, err error) {
	// Another start can write here now, and it writes its .gitignore before each other file, so that file is read last.
	entries, err := os.ReadDir(state)
	if err != nil {
		return false, fmt.Errorf("inspect the state folder: %w", err)
	}
	gitignore := filepath.Join(state, gitignoreFile)
	rules, err := readNoLink(gitignore)
	if errors.Is(err, syscall.ELOOP) {
		return false, fmt.Errorf("%s is a link, which git does not follow, %w", gitignore, errForeignState)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("inspect the state folder: %w", err)
	}
	for line := range strings.Lines(string(rules)) {
		if strings.HasPrefix(line, "!") {
			return false, fmt.Errorf("%s has a line that starts with !, %w", gitignore, errForeignState)
		}
		hidden = hidden || strings.TrimRight(line, " \r\n") == hideAll
	}
	if hidden {
		return true, nil
	}
	if strings.TrimSpace(string(rules)) != "" {
		return false, fmt.Errorf("%s has no line *, %w", gitignore, errForeignState)
	}
	foreign := false
	for _, entry := range entries {
		switch entry.Name() {
		case runnerTokenFile, commandsTokenFile, controlPlaneStateFile, loginAnswerFile:
			return false, nil
		case gitignoreFile, ".DS_Store", "lost+found":
		default:
			foreign = true
		}
	}
	if foreign {
		return false, fmt.Errorf("%s holds other files and has no .gitignore with the line *, %w", state, errForeignState)
	}
	return false, nil
}

func readNoLink(path string) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

func refuseForeignState(configPath string) error {
	state, err := statePath(configPath, "")
	if err != nil {
		return err
	}
	if _, err := checkState(state); errors.Is(err, errForeignState) {
		return err
	}
	return nil
}

func ensureStateDirectory(path, logPrefix string, output io.Writer) error {
	if err := ensureDirectory(path); err != nil {
		return err
	}
	if err := hideFromGit(path); err != nil {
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
