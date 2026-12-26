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

var errLocked = errors.New("another program holds the lock")

var stateLockWait = 5 * time.Second

const tokenCallWait = 10 * time.Second

func ensureCommandsToken(ctx context.Context, people *identity.Store, configPath string, log io.Writer) (name string, err error) {
	path, err := statePath(configPath, commandsTokenFile)
	if err != nil {
		return "", err
	}
	directory := filepath.Dir(path)
	if err := ensureStateDirectory(directory, "tsune: ", log); err != nil {
		return "", err
	}
	flag := configFlagFor(configPath)
	name, err = ensureTokenFile(ctx, people, path, "tsune start"+flag, flag, issueCommandsToken)
	return name, replaceCommandsToken(err, "tsune start"+flag)
}

type issueToken func(ctx context.Context, people *identity.Store) (name, secret string, err error)

func ensureTokenFile(ctx context.Context, people *identity.Store, path, startAgain, flag string, issue issueToken) (name string, err error) {
	directory := filepath.Dir(path)
	unlock, err := lockDirectory(ctx, directory)
	if errors.Is(err, errLocked) {
		return "", fmt.Errorf("%w; stop it, then run %s again", err, startAgain)
	}
	if err != nil {
		return "", err
	}
	defer unlock()

	temporary := temporaryFor(path)
	secret, err := readCommandsToken(path)
	if errors.Is(err, fs.ErrNotExist) {
		return installToken(ctx, people, path, temporary, flag, issue)
	}
	if err != nil {
		return "", err
	}
	known, err := people.Authenticate(ctx, secret)
	if errors.Is(err, identity.ErrNotFound) {
		return "", unusableToken{path, "holds a token that does not work"}
	}
	if err != nil {
		return "", err
	}
	tokens, err := people.ListTokens(ctx)
	if err != nil {
		return "", err
	}
	if token, found := activeToken(tokens, known.Name); !found || !isCommandsToken(token) {
		return "", unusableToken{path, "holds a token of another kind, and the commands need a full operator token with no owner and no end"}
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

type unusableToken struct{ path, problem string }

func (u unusableToken) Error() string { return u.path + " " + u.problem }

func replaceCommandsToken(err error, startAgain string) error {
	if unusable := (unusableToken{}); !errors.As(err, &unusable) {
		return err
	}
	return fmt.Errorf("%w; delete it, then run %s again to get a new token", err, startAgain)
}

func readCommandsToken(path string) (string, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return "", unusableToken{path, "is a link"}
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
		return "", unusableToken{path, "is not a regular file"}
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", unusableToken{path, "is open to other users of this machine"}
	}
	body, err := io.ReadAll(io.LimitReader(file, maxCommandsToken))
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(body))
	if token == "" {
		return "", unusableToken{path, "is empty"}
	}
	return token, nil
}

// temporaryFor also removes the file that a stopped command left.
func temporaryFor(path string) string {
	temporary := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".tmp")
	_ = os.Remove(temporary)
	return temporary
}

func installToken(ctx context.Context, people *identity.Store, path, temporary, flag string, issue issueToken) (name string, err error) {
	made := false
	err = writePrivateFile(path, temporary, func() (secret string, err error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		// A stop in the middle of the commit would leave a token that nobody can read.
		making, cancel := context.WithTimeout(context.WithoutCancel(ctx), tokenCallWait)
		defer cancel()
		name, secret, err = issue(making, people)
		made = err == nil
		return secret, err
	})
	if err == nil || !made {
		return name, err
	}
	// Nobody can read this token, so it ends also when the start ends now.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tokenCallWait)
	defer cancel()
	if revokeErr := people.RevokeToken(ctx, name); revokeErr != nil && !errors.Is(revokeErr, identity.ErrNotFound) {
		err = fmt.Errorf("%w. The new token %s is still active, because the server cannot revoke it: %w. Run tsune token revoke %s%s", err, name, revokeErr, shellWord(name), flag)
	}
	return "", err
}

func writePrivateFile(path, temporary string, content func() (string, error)) error {
	// The file opens first, so a folder that refuses it ends no old token and leaves no new one that nobody can read.
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(temporary)
	defer file.Close()
	line, err := content()
	if err != nil {
		return fmt.Errorf("make the content of %s: %w", path, err)
	}
	if _, err := file.WriteString(line + "\n"); err != nil {
		return err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(temporary, path)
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
			return nil, fmt.Errorf("%w on %s", errLocked, path)
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
}
