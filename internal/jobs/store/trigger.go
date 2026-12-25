package jobstore

import (
	"encoding/json"
	"fmt"

	"github.com/LeonBerner/jidoka/internal/jobs/record"
)

func encodeLater(later record.Later) (string, error) {
	if later.IsZero() {
		return "", nil
	}
	encoded, err := json.Marshal(later)
	if err != nil {
		return "", fmt.Errorf("encode later jobs: %w", err)
	}
	return string(encoded), nil
}

func decodeLater(raw string) (record.Later, error) {
	var later record.Later
	if raw == "" {
		return later, nil
	}
	if err := json.Unmarshal([]byte(raw), &later); err != nil {
		return record.Later{}, fmt.Errorf("decode stored later jobs: %w", err)
	}
	return later, nil
}
