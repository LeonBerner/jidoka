package ship

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

// ParseCheckCause reads contract.CheckCauseFile strictly: one JSON object with
// only the fields runnerv1.CheckCause has, and a cause it names. Whitespace in
// the evidence collapses to single spaces.
func ParseCheckCause(body []byte) (runnerv1.CheckCause, error) {
	name := contract.CheckCauseFile
	if len(body) > runnerv1.MaxControlFileBytes {
		return runnerv1.CheckCause{}, fmt.Errorf("%s is larger than %d KiB", name, runnerv1.MaxControlFileBytes>>10)
	}
	var cause runnerv1.CheckCause
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cause); err != nil {
		return runnerv1.CheckCause{}, fmt.Errorf("%s is not valid JSON: %w", name, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return runnerv1.CheckCause{}, errors.New(name + " must hold one JSON object")
	}
	cause.Evidence = OneLine(cause.Evidence)
	if err := cause.Validate(); err != nil {
		return runnerv1.CheckCause{}, fmt.Errorf("%s: %w", name, err)
	}
	return cause, nil
}
