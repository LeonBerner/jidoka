package githubapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"
)

const (
	keyCommandTimeout   = 20 * time.Second
	keyCommandWaitDelay = 5 * time.Second
)

var errKeyTooLarge = fmt.Errorf("is larger than %d bytes", maxKeyBytes)

// KeySource names either a File or a Command that prints the key. The command runs in Directory.
type KeySource struct {
	File      string
	Command   []string
	Directory string
}

func (s KeySource) name() string {
	if len(s.Command) > 0 {
		return "from the command " + s.Command[0]
	}
	return s.File
}

func (s KeySource) read(ctx context.Context) ([]byte, error) {
	if len(s.Command) > 0 {
		return runKeyCommand(ctx, s.Command, s.Directory)
	}
	file, err := os.Open(s.File)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var key boundedKey
	if _, err := io.Copy(&key, file); err != nil {
		return nil, err
	}
	return key.body.Bytes(), nil
}

// Load reads the source once, and returns the hash of the bytes that it read with the app.
func Load(ctx context.Context, id int64, source KeySource) (*App, [sha256.Size]byte, error) {
	body, err := source.read(ctx)
	if err != nil {
		return nil, [sha256.Size]byte{}, fmt.Errorf("read the GitHub App private key %s: %w", source.name(), err)
	}
	key, err := parseKey(body)
	if err != nil {
		return nil, [sha256.Size]byte{}, fmt.Errorf("the GitHub App private key %s: %w", source.name(), err)
	}
	return New(id, key), sha256.Sum256(body), nil
}

func runKeyCommand(ctx context.Context, argv []string, directory string) ([]byte, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, keyCommandTimeout, fmt.Errorf("the command ran for more than %s", keyCommandTimeout))
	defer cancel()
	var key boundedKey
	command := exec.CommandContext(ctx, argv[0], argv[1:]...)
	command.Dir = directory
	command.WaitDelay = keyCommandWaitDelay
	command.Stdout = &key
	err := command.Run()
	switch {
	case key.tooLarge:
		return nil, errKeyTooLarge
	case err != nil && ctx.Err() != nil:
		return nil, context.Cause(ctx)
	case err != nil:
		// The command's stderr can hold a secret, and this error reaches the log.
		return nil, fmt.Errorf("%w (run the command by hand to see its output)", err)
	case key.body.Len() == 0:
		return nil, errors.New("the command printed nothing")
	}
	return key.body.Bytes(), nil
}

// boundedKey does not embed its buffer, because io.Copy would then use ReadFrom and skip the limit.
type boundedKey struct {
	body     bytes.Buffer
	tooLarge bool
}

func (k *boundedKey) Write(chunk []byte) (int, error) {
	if k.body.Len()+len(chunk) > maxKeyBytes {
		k.tooLarge = true
		return 0, errKeyTooLarge
	}
	return k.body.Write(chunk)
}
