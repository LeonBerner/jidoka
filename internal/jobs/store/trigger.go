package jobstore

import (
	"encoding/json"
	"fmt"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// A Trigger is written to the outbox in the transaction of the parent's state change, so a
// crash never loses it. Its SourceKey makes a second delivery a no-op.
type Trigger struct {
	SourceKey   string            `json:"source_key"`
	ParentJobID string            `json:"parent_job_id"`
	Pipeline    string            `json:"pipeline"`
	Repo        string            `json:"repo"`
	Title       string            `json:"title,omitempty"`
	Prompt      string            `json:"prompt"`
	Vars        map[string]string `json:"vars,omitempty"`
	MergeSHA    string            `json:"merge_sha,omitempty"`
	SourceURL   string            `json:"source_url,omitempty"`
	CreatedBy   string            `json:"created_by,omitempty"`
	ActsFor     jobs.ActsFor      `json:"acts_for,omitempty"`
	// The repository has to be Home or one of its projects again when the
	// trigger is sent, which may be days after the plan.
	Home  string `json:"home,omitempty"`
	Later Later  `json:"later,omitzero"`
}

// Each Trigger in Later has no source key, parent or merge commit yet, since
// the job that starts it gives them.
type Later struct {
	OnPR    []Trigger `json:"on_pr,omitempty"`
	OnMerge []Trigger `json:"on_merge,omitempty"`
}

func (l Later) IsZero() bool { return len(l.OnPR) == 0 && len(l.OnMerge) == 0 }

func encodeLater(later Later) (string, error) {
	if later.IsZero() {
		return "", nil
	}
	encoded, err := json.Marshal(later)
	if err != nil {
		return "", fmt.Errorf("encode later jobs: %w", err)
	}
	return string(encoded), nil
}

func decodeLater(raw string) (Later, error) {
	var later Later
	if raw == "" {
		return later, nil
	}
	if err := json.Unmarshal([]byte(raw), &later); err != nil {
		return Later{}, fmt.Errorf("decode stored later jobs: %w", err)
	}
	return later, nil
}
