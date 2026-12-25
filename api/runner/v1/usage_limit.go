package runnerv1

import (
	"errors"
	"fmt"
	"regexp"
	"time"
)

// MaxUsageLimitBytes bounds each text of a UsageLimit.
const MaxUsageLimitBytes = 64

// UsageLimit is a harness's usage limit that stopped a step: the subscription's
// session or weekly allowance ran out, and comes back at ResetsAt.
type UsageLimit struct {
	// Harness is the harness that hit it, such as claude or codex. It is empty
	// for a step that asked through retry-at.
	Harness string `json:"harness,omitempty"`
	// Kind is which limit, as the harness names it, such as five_hour or
	// seven_day. Empty when the harness does not say.
	Kind     string    `json:"kind,omitempty"`
	ResetsAt time.Time `json:"resets_at"`
	// Source says where ResetsAt came from: the harness's event, its message,
	// a probe delay when it said no time, or the step's retry-at.
	Source string `json:"source,omitempty"`
}

const (
	LimitFromEvent   = "event"
	LimitFromMessage = "message"
	LimitFromProbe   = "probe"
	LimitFromStep    = "step"
)

var usageLimitWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@/ ()-]*$`)

// Validate reports a usage limit that a step could write but no harness
// would: a step can write usage.json, so the control plane checks it.
func (l UsageLimit) Validate() error {
	if l.ResetsAt.IsZero() {
		return errors.New("a usage limit needs the time it resets")
	}
	for name, text := range map[string]string{"harness": l.Harness, "kind": l.Kind, "source": l.Source} {
		if text != "" && (len(text) > MaxUsageLimitBytes || !usageLimitWord.MatchString(text)) {
			return fmt.Errorf("a usage limit's %s must be a word of at most %d bytes", name, MaxUsageLimitBytes)
		}
	}
	return nil
}
