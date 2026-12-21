package runnerv1

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// LinkedJobsFile is the control file a planning step usually writes for a
// trigger step with from: the linked jobs to start. A checkpoint keeps it,
// because a gate usually comes between the step that writes it and the trigger.
const LinkedJobsFile = "jobs.json"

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

// CountLinkedJobs counts entries and the entries under them, which is what a
// trigger step's max bounds.
func CountLinkedJobs(entries []LinkedJob) int {
	count := len(entries)
	for _, entry := range entries {
		count += CountLinkedJobs(entry.OnPR) + CountLinkedJobs(entry.OnMerge)
	}
	return count
}

// ParseLinkedJobs reads a trigger step's control file: a JSON array of
// LinkedJob with no other field. The array has at most limit entries, with
// the ones under on_pr and on_merge counted. An empty array is valid and
// starts nothing.
func ParseLinkedJobs(body []byte, limit int) ([]LinkedJob, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, errors.New("it is empty, and must be a JSON array")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var entries []LinkedJob
	if err := decoder.Decode(&entries); err != nil {
		return nil, fmt.Errorf("it is not a JSON array of linked jobs: %w", err)
	}
	if decoder.More() {
		return nil, errors.New("it holds more than one JSON value")
	}
	if entries == nil {
		return nil, errors.New("it is null, and must be a JSON array")
	}
	if count := CountLinkedJobs(entries); count > limit {
		return nil, fmt.Errorf("it has %d entries, and the step allows at most %d", count, limit)
	}
	if err := validateLinkedJobs(entries, "entry"); err != nil {
		return nil, err
	}
	return entries, nil
}

func validateLinkedJobs(entries []LinkedJob, place string) error {
	for index, entry := range entries {
		if err := entry.Validate(); err != nil {
			return fmt.Errorf("%s %d: %w", place, index+1, err)
		}
		within := fmt.Sprintf("%s %d", place, index+1)
		if err := validateLinkedJobs(entry.OnPR, within+" on_pr"); err != nil {
			return err
		}
		if err := validateLinkedJobs(entry.OnMerge, within+" on_merge"); err != nil {
			return err
		}
	}
	return nil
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
