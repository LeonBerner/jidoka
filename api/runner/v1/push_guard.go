package runnerv1

import (
	"errors"
	"fmt"
	"strings"
)

// The variables jidoka push reads besides the job's own.
const (
	// PushGuardEnv holds the run's PushGuard as JSON. It is in the environment,
	// not in the control directory, which a step can rewrite for the steps after
	// it.
	PushGuardEnv = "JIDOKA_PUSH_GUARD"
	// PushAllowedByEnv names who let a held push through. Only the step that
	// held gets it, in the run that carries on from that step.
	PushAllowedByEnv = "JIDOKA_PUSH_ALLOWED_BY"
	// SecretNamesEnv names, separated by commas, the variables of the step that
	// hold the runner's secrets, besides the forge token. It never holds a value.
	SecretNamesEnv = "JIDOKA_SECRET_NAMES"
)

// PushGuard is what jidoka push checks a change against before it pushes it.
// Protect and Allow are git pathspecs read from the repository's root as if
// each began with :(glob,icase). Secrets of a known shape always hold a push,
// so no field turns that off.
type PushGuard struct {
	// Protect are the paths a change may not touch, less those in Allow.
	Protect []string `json:"protect"`
	Allow   []string `json:"allow,omitempty"`
	// MaxFiles and MaxBytes are the most files a change may touch and the most
	// bytes its patch may have.
	MaxFiles int   `json:"max_files"`
	MaxBytes int64 `json:"max_bytes"`
	// Scanner is a shell command that reads the patch on stdin and exits with 0
	// when the change may be pushed. Empty runs none.
	Scanner string `json:"scanner,omitempty"`
}

const (
	// PushHeldFile is where jidoka push leaves a PushHeld, in the control
	// directory, when it holds a push.
	PushHeldFile = "push-held.json"
	// MaxPushFindings and MaxPushFindingBytes bound a PushHeld, which the
	// control plane keeps with the job.
	MaxPushFindings     = 20
	MaxPushFindingBytes = 400
)

// PushHeld is why jidoka push pushed nothing: what it found in the change.
// A finding names a path or a line, never a secret's value.
type PushHeld struct {
	Findings []string `json:"findings"`
}

// Validate reports a PushHeld jidoka push could not have written.
func (h PushHeld) Validate() error {
	if len(h.Findings) == 0 {
		return errors.New("a held push needs a finding")
	}
	if len(h.Findings) > MaxPushFindings {
		return fmt.Errorf("a held push has at most %d findings", MaxPushFindings)
	}
	for _, finding := range h.Findings {
		if strings.TrimSpace(finding) == "" || len(finding) > MaxPushFindingBytes {
			return fmt.Errorf("a held push's finding must have from 1 to %d bytes", MaxPushFindingBytes)
		}
	}
	return nil
}
