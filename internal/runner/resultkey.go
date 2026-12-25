package runner

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// ResultKey signs the result of a run in a container. In a container the steps
// have the same user as the runner, so they can write where the runner writes.
// The connector makes a new key for each run, and the runner in the container
// takes it before any step starts. A step therefore cannot sign a result, and
// the connector refuses each result that the key did not sign.
type ResultKey []byte

const resultKeyBytes = 32

func NewResultKey() ResultKey {
	key := make(ResultKey, resultKeyBytes)
	_, _ = rand.Read(key)
	return key
}

type sealedResult struct {
	Result json.RawMessage `json:"result"`
	MAC    []byte          `json:"mac"`
}

func (key ResultKey) mac(body []byte) []byte {
	sum := hmac.New(sha256.New, key)
	sum.Write(body)
	return sum.Sum(nil)
}

// Seal is the body that WriteResult writes.
func (key ResultKey) Seal(result runnerv1.Completion) ([]byte, error) {
	if len(key) != resultKeyBytes {
		return nil, errors.New("sign sandbox result: the run has no key")
	}
	body, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("encode sandbox result: %w", err)
	}
	return json.Marshal(sealedResult{Result: body, MAC: key.mac(body)})
}

// OpenResult reads a result that WriteResult wrote with the same key.
func OpenResult(body []byte, key ResultKey) (runnerv1.Completion, error) {
	var sealed sealedResult
	if err := json.Unmarshal(body, &sealed); err != nil {
		return runnerv1.Completion{}, err
	}
	if len(key) != resultKeyBytes || !hmac.Equal(sealed.MAC, key.mac(sealed.Result)) {
		return runnerv1.Completion{}, errors.New("the run's key did not sign the result")
	}
	var result runnerv1.Completion
	if err := json.Unmarshal(sealed.Result, &result); err != nil {
		return runnerv1.Completion{}, err
	}
	return result, nil
}

// WriteResultKey writes the key for TakeResultKey.
func WriteResultKey(path string, key ResultKey) error {
	return os.WriteFile(path, key, 0o600)
}

// TakeResultKey reads the key and removes it, so no step finds it.
func TakeResultKey(path string) (ResultKey, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read the run's key: %w", err)
	}
	key, readErr := io.ReadAll(io.LimitReader(file, resultKeyBytes+1))
	closeErr := file.Close()
	if err := errors.Join(readErr, closeErr, os.Remove(path)); err != nil {
		return nil, fmt.Errorf("read the run's key: %w", err)
	}
	if len(key) != resultKeyBytes {
		return nil, errors.New("read the run's key: it is not valid")
	}
	return key, nil
}
