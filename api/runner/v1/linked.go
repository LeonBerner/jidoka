package runnerv1

import (
	"errors"
	"fmt"
	"strings"
)

// MaxLinkedJobTitleBytes bounds an entry's title. Its prompt is bounded only by
// the file, MaxControlFileBytes.
const MaxLinkedJobTitleBytes = 200

// LinkedJob is one entry of a trigger step's control file: a linked job to
// start in Repo with Prompt. Pipeline is one of the step's pipelines, its first
// when empty, and Vars its inputs. OnPR are the entries that start when this
// job's pull request opens. OnMerge are those that start when it merges. Each
// is a linked job of this one. A step wrote it, so the control plane trusts
// none of it.
type LinkedJob struct {
	Repo     string            `json:"repo"`
	Title    string            `json:"title,omitempty"`
	Prompt   string            `json:"prompt"`
	Pipeline string            `json:"pipeline,omitempty"`
	Vars     map[string]string `json:"vars,omitempty"`
	OnPR     []LinkedJob       `json:"on_pr,omitempty"`
	OnMerge  []LinkedJob       `json:"on_merge,omitempty"`
}

// Validate reports an entry that names no repository or has no prompt, or
// whose title is too long. Whether the repository and pipeline may be used is
// for the control plane to say.
func (j LinkedJob) Validate() error {
	switch {
	case strings.TrimSpace(j.Repo) == "":
		return errors.New("repo is required")
	case strings.TrimSpace(j.Prompt) == "":
		return errors.New("prompt is required")
	case len(j.Title) > MaxLinkedJobTitleBytes:
		return fmt.Errorf("title is longer than %d bytes", MaxLinkedJobTitleBytes)
	}
	return nil
}
