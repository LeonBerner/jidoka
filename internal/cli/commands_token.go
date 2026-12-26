package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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

var errDirectoryLocked = errors.New("another program holds the lock")

func ensureCommandsToken(ctx context.Context, people *identity.Store, configPath string, log io.Writer) (name string, err error) {
	path, err := statePath(configPath, commandsTokenFile)
	if err != nil {
		return "", err
	}
	directory := filepath.Dir(path)
	if err := ensureStateDirectory(directory, "tsune: ", log); err != nil {
		return "", err
	}
	unlock, err := lockDirectory(ctx, directory)
	if err != nil {
		return "", err
	}
	defer unlock()

	temporary := filepath.Join(directory, "."+commandsTokenFile+".tmp")
	_ = os.Remove(temporary)
	secret, err := readCommandsToken(path)
	if errors.Is(err, fs.ErrNotExist) {
		return installCommandsToken(ctx, people, path, temporary)
	}
	if err != nil {
		return "", err
	}
	known, err := people.Authenticate(ctx, secret)
	if errors.Is(err, identity.ErrNotFound) {
		return "", replaceCommandsToken(path, "holds a token that does not work")
	}
	if err != nil {
		return "", err
	}
	tokens, err := people.ListTokens(ctx)
	if err != nil {
		return "", err
	}
	if token, found := activeToken(tokens, known.Name); !found || !isCommandsToken(token) {
		return "", replaceCommandsToken(path, "holds a token of another kind, and the commands need a full operator token with no owner and no end")
	}
	return known.Name, nil
}

func activeToken(tokens []identity.TokenInfo, name string) (identity.TokenInfo, bool) {
	at := slices.IndexFunc(tokens, func(token identity.TokenInfo) bool { return token.Name == name && token.RevokedAt == nil })
	if at < 0 {
		return identity.TokenInfo{}, false
	}
	return tokens[at], true
}

func isCommandsToken(token identity.TokenInfo) bool {
	return token.Role == identity.RoleOperator && token.Scope == identity.ScopeAll && token.OwnerID == "" && token.ExpiresAt == nil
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

func installCommandsToken(ctx context.Context, people *identity.Store, path, temporary string) (name string, err error) {
	// The file opens before the token exists, so a folder that refuses it leaves no token that nobody can read.
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	defer os.Remove(temporary)
	defer file.Close()
	name, secret, err := issueCommandsToken(ctx, people)
	if err != nil {
		return "", fmt.Errorf("make the token of %s: %w", path, err)
	}
	if _, err := file.WriteString(secret + "\n"); err != nil {
		return name, err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return name, err
	}
	return name, os.Rename(temporary, path)
}

func issueCommandsToken(ctx context.Context, people *identity.Store) (name, secret string, err error) {
	tokens, err := people.ListTokens(ctx)
	if err != nil {
		return "", "", err
	}
	name = commandsTokenName
	for next := 2; ; next++ {
		token, active := activeToken(tokens, name)
		if active && isCommandsToken(token) {
			secret, err = people.RegenerateToken(ctx, name, identity.Maker{})
			return name, secret, err
		}
		if !active {
			secret, err = people.CreateToken(ctx, name, identity.RoleOperator)
			if !errors.Is(err, identity.ErrTokenNameUsed) {
				return name, secret, err
			}
		}
		name = fmt.Sprintf("%s-%d", commandsTokenName, next)
	}
}

func lockDirectory(ctx context.Context, path string) (unlock func(), err error) {
	directory, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(stateLockWait)
	for {
		err = flock(directory, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { directory.Close() }, nil
		}
		if errors.Is(err, syscall.EWOULDBLOCK) && ctx.Err() == nil && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		directory.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w on %s; stop it, then try again", errDirectoryLocked, path)
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
}
