package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// CountLinkedJobs counts entries and the entries under them, which is what a
// trigger step's max bounds.
func CountLinkedJobs(entries []runnerv1.LinkedJob) int {
	count := len(entries)
	for _, entry := range entries {
		count += CountLinkedJobs(entry.OnPR) + CountLinkedJobs(entry.OnMerge)
	}
	return count
}

// ParseLinkedJobs reads a trigger step's control file: a JSON array of
// linked jobs with no other field. The array has at most limit entries, with
// the ones under on_pr and on_merge counted. An empty array is valid and
// starts nothing.
func ParseLinkedJobs(body []byte, limit int) ([]runnerv1.LinkedJob, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, errors.New("it is empty, and must be a JSON array")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var entries []runnerv1.LinkedJob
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

func validateLinkedJobs(entries []runnerv1.LinkedJob, place string) error {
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
