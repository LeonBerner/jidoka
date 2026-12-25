package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func ParseHoldout(body []byte) (runnerv1.Holdout, error) {
	var holdout runnerv1.Holdout
	if len(body) > runnerv1.MaxControlFileBytes {
		return holdout, fmt.Errorf("%s is larger than %d KiB", HoldoutFile, runnerv1.MaxControlFileBytes>>10)
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&holdout); err != nil {
		return runnerv1.Holdout{}, fmt.Errorf("%s is not valid JSON: %w", HoldoutFile, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return runnerv1.Holdout{}, fmt.Errorf("%s must hold one JSON object", HoldoutFile)
	}
	if err := holdout.Validate(); err != nil {
		return runnerv1.Holdout{}, fmt.Errorf("%s: %w", HoldoutFile, err)
	}
	return holdout, nil
}
