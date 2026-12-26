package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/LeonBerner/tsune/internal/identity"
)

const (
	commandsTokenFile = "commands.token"
	commandsTokenName = "local-commands"
	maxCommandsToken  = 4 << 10
)

var stateLockWait = 5 * time.Second

func ensureCommandsToken(ctx context.Context, people *identity.Store, configPath string, log io.Writer) (name string, err error) {
	path, err := statePath(configPath, commandsTokenFile)
	if err != nil {
		return "", err
	}
	directory := filepath.Dir(path)
	if err := ensureStateDirectory(directory, io.Discard); err != nil {
		return "", err
	}
	unlock, err := lockDirectory(directory)
	if err != nil {
		return "", err
	}
	defer unlock()

	token, err := readCommandsToken(path)
	if errors.Is(err, fs.ErrNotExist) {
		return installCommandsToken(ctx, people, path)
	}
	if err != nil {
		return "", err
	}
	known, err := people.Authenticate(ctx, token)
	if errors.Is(err, identity.ErrNotFound) {
		return "", replaceCommandsToken(path, "holds a token that does not work")
	}
	return known.Name, err
}

func replaceCommandsToken(path, problem string) error {
	return fmt.Errorf("%s %s; delete it, then run tsune start again to get a new token", path, problem)
}

func readCommandsToken(path string) (string, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return "", replaceCommandsToken(path, "is a link")
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", replaceCommandsToken(path, "is not a regular file")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", replaceCommandsToken(path, "is open to other users of this machine")
	}
	body, err := io.ReadAll(io.LimitReader(file, maxCommandsToken))
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(body))
	if token == "" {
		return "", replaceCommandsToken(path, "is empty")
	}
	return token, nil
}

func installCommandsToken(ctx context.Context, people *identity.Store, path string) (name string, err error) {
	// The file opens before the token exists, so a folder that refuses it leaves no token that nobody can read.
	file, err := os.CreateTemp(filepath.Dir(path), "."+commandsTokenFile+"-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	name, token, err := issueCommandsToken(ctx, people)
	if err != nil {
		return "", fmt.Errorf("make the token of %s: %w", path, err)
	}
	if _, err := file.WriteString(token + "\n"); err != nil {
		return name, err
	}
	if err := file.Close(); err != nil {
		return name, err
	}
	return name, os.Rename(file.Name(), path)
}

func issueCommandsToken(ctx context.Context, people *identity.Store) (name, token string, err error) {
	name = commandsTokenName
	for next := 2; ; next++ {
		token, err = people.CreateToken(ctx, name, identity.RoleOperator)
		if errors.Is(err, identity.ErrTokenExists) {
			token, err = people.RegenerateToken(ctx, name, identity.Maker{})
		}
		if !errors.Is(err, identity.ErrTokenNameUsed) {
			return name, token, err
		}
		name = fmt.Sprintf("%s-%d", commandsTokenName, next)
	}
}

func lockDirectory(path string) (unlock func(), err error) {
	directory, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(directory.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		directory.Close()
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return func() { directory.Close() }, nil
}
