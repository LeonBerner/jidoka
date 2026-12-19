package runnerv1

import (
	"errors"
	"fmt"
	"regexp"
	"time"
)

const (
	// ExitUsageLimit is the exit status, EX_TEMPFAIL from sysexits.h, of a step
	// that stopped because a harness hit its usage limit. jidoka agent exits
	// with it when its agent reported one. Any other step exits with it and
	// leaves RetryAtFile to ask for the same retry.
	ExitUsageLimit = 75
	// RetryAtFile is where a step that exits ExitUsageLimit leaves when to try
	// again, an RFC 3339 time, in the control directory.
	RetryAtFile = "retry-at"
	// MaxUsageLimitBytes bounds each text of a UsageLimit.
	MaxUsageLimitBytes = 64
)

// UsageLimit is a harness's usage limit that stopped a step: the subscription's
// session or weekly allowance ran out, and comes back at ResetsAt.
type UsageLimit struct {
	// Harness is the harness that hit it, such as claude or codex. It is empty
	// for a step that asked through RetryAtFile.
	Harness string `json:"harness,omitempty"`
	// Kind is which limit, as the harness names it, such as five_hour or
	// seven_day. Empty when the harness does not say.
	Kind     string    `json:"kind,omitempty"`
	ResetsAt time.Time `json:"resets_at"`
	// Source says where ResetsAt came from: the harness's event, its message,
	// a probe delay when it said no time, or the step's RetryAtFile.
	Source string `json:"source,omitempty"`
}

const (
	LimitFromEvent   = "event"
	LimitFromMessage = "message"
	LimitFromProbe   = "probe"
	LimitFromStep    = "step"
)

var usageLimitWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@/ ()-]*$`)

// Validate reports a usage limit a step could have written but no harness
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
