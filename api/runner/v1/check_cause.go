package runnerv1

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"
)

// CheckCauseFile is where the agent of a run sent to fix a failed check says why
// the check failed, in the control directory.
const CheckCauseFile = "check-cause.json"

// FailedCheckEnv names, to a run's steps, the failed check PR Steward sent the
// run to fix. A run with none does not have it.
const FailedCheckEnv = "JIDOKA_FAILED_CHECK"

// The causes a run's agent may give for a failed check.
const (
	// CauseRegression is a failure the change caused, which the run fixes.
	CauseRegression = "regression"
	// CauseFailsOnBase is a check that fails on the base branch too, so no
	// change to the pull request fixes it.
	CauseFailsOnBase = "fails_on_base"
	// CauseFlaky is a check that fails now and then, whatever the change.
	CauseFlaky = "flaky"
	// CauseUnknown is a failure the agent could not explain.
	CauseUnknown = "unknown"
)

const (
	// MaxCauseEvidenceRunes caps the sentence of evidence.
	MaxCauseEvidenceRunes = 500
	// MaxCausePaths caps the files a cause names.
	MaxCausePaths = 20
	// MaxCausePathRunes caps one path.
	MaxCausePathRunes = 300
)

// CheckCause is why a failed check failed, as the agent of the run sent to fix
// it said in CheckCauseFile.
type CheckCause struct {
	Cause string `json:"cause"`
	// Evidence says, in a sentence, what shows the cause.
	Evidence string `json:"evidence"`
	// Paths are the files the failure is in, relative to the repository's
	// root, where the agent could tell.
	Paths []string `json:"paths,omitempty"`
}

// Validate reports a cause that no runner could read from a valid file.
func (c CheckCause) Validate() error {
	switch c.Cause {
	case CauseRegression, CauseFailsOnBase, CauseFlaky, CauseUnknown:
	case "":
		return errors.New("the cause is empty")
	default:
		return fmt.Errorf("the cause %q is not one of regression, fails_on_base, flaky or unknown", c.Cause)
	}
	if strings.TrimSpace(c.Evidence) == "" {
		return errors.New("the cause has no evidence")
	}
	if utf8.RuneCountInString(c.Evidence) > MaxCauseEvidenceRunes {
		return fmt.Errorf("the evidence is longer than %d characters", MaxCauseEvidenceRunes)
	}
	if strings.ContainsAny(c.Evidence, "\r\n") {
		return errors.New("the evidence is more than one line")
	}
	if len(c.Paths) > MaxCausePaths {
		return fmt.Errorf("the cause names more than %d paths", MaxCausePaths)
	}
	for i, file := range c.Paths {
		if err := validCausePath(file); err != nil {
			return fmt.Errorf("path %d: %w", i+1, err)
		}
	}
	return nil
}

func validCausePath(file string) error {
	switch {
	case file == "":
		return errors.New("it is empty")
	case utf8.RuneCountInString(file) > MaxCausePathRunes:
		return fmt.Errorf("it is longer than %d characters", MaxCausePathRunes)
	case strings.ContainsAny(file, "\r\n\x00\\"):
		return errors.New("it holds a line break, a NUL or a backslash")
	case path.IsAbs(file) || path.Clean(file) != file || file == "." || strings.HasPrefix(file, "../"):
		return fmt.Errorf("%q is not a clean path inside the repository", file)
	}
	return nil
}
