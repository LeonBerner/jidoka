package jobstore

import "github.com/LeonBerner/jidoka/internal/jobs"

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
}
