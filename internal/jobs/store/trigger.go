package jobstore

import (
	"encoding/json"
	"fmt"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// Trigger is a child job a trigger step or an on_merge rule asks for. It is written to the
// outbox in the transaction of the parent's state change, so a crash never loses it, and
// its SourceKey is the child's source key, so intake makes a second delivery a no-op.
type Trigger struct {
	SourceKey   string `json:"source_key"`
	ParentJobID string `json:"parent_job_id"`
	Pipeline    string `json:"pipeline"`
	Repo        string `json:"repo"`
	// Title is the child's title, when its trigger gave one. Without one the
	// child takes its title from its prompt.
	Title     string            `json:"title,omitempty"`
	Prompt    string            `json:"prompt"`
	Vars      map[string]string `json:"vars,omitempty"`
	MergeSHA  string            `json:"merge_sha,omitempty"`
	SourceURL string            `json:"source_url,omitempty"`
	CreatedBy string            `json:"created_by,omitempty"`
	// ActsFor is whom the parent acts for, and so the child.
	ActsFor jobs.ActsFor `json:"acts_for,omitempty"`
	// Home is the repository of the job whose plan listed this one, set when
	// the plan put it under another entry. The repository has to be Home or
	// one of its projects again when the trigger is sent, which may be days
	// after the plan.
	Home string `json:"home,omitempty"`
	// Later are the linked jobs the child starts when its pull request opens
	// or merges, as the plan listed them under it.
	Later Later `json:"later,omitzero"`
}

// Later are the linked jobs a job starts when its pull request opens (OnPR)
// and when it merges (OnMerge). The control plane checked each when the plan
// reported it. Each is a Trigger with no source key, parent or merge commit
// yet, since the job that starts it gives them.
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
