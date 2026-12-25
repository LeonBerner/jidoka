package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// ParsePushHeld strictly checks the body of a push-held.json, which any step
// can write.
func ParsePushHeld(body []byte) (runnerv1.PushHeld, error) {
	var held runnerv1.PushHeld
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&held); err != nil {
		return runnerv1.PushHeld{}, fmt.Errorf("%s is not valid JSON: %w", PushHeldFile, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return runnerv1.PushHeld{}, fmt.Errorf("%s must hold one JSON object", PushHeldFile)
	}
	if err := held.Validate(); err != nil {
		return runnerv1.PushHeld{}, fmt.Errorf("%s: %w", PushHeldFile, err)
	}
	return held, nil
}
