package jobs

import (
	"fmt"
	"strings"
)

// LineComment is what a person said about one line of the change at a gate.
type LineComment struct {
	// Commit is empty for a change that the job did not commit.
	Commit string
	// Parent is set only for a merge, and names the parent that it is compared with.
	Parent string
	Path   string
	Line   int
	// Old says that Line counts in the file before the change.
	Old  bool
	Code string
	Body string
}

func (c LineComment) String() string {
	where := fmt.Sprintf("%s, line %d", c.Path, c.Line)
	if c.Old {
		where += " before the change"
	}
	if c.Commit == "" {
		where += ", not committed"
	} else {
		where += ", in commit " + c.Commit[:min(len(c.Commit), 12)]
	}
	if c.Parent != "" {
		where += " against its parent " + c.Parent[:min(len(c.Parent), 12)]
	}
	return fmt.Sprintf("%s:\n> %s\n%s", where, c.Code, c.Body)
}

// Text is one entry of the job's log, because the newest entry says what the
// next run does.
func (e GateSentBack) Text(gateStep string) string {
	text := "Sent back"
	if gateStep != "" {
		text += fmt.Sprintf(" gate %q", gateStep)
	}
	text += fmt.Sprintf(" to step %q", e.ToStep)
	if e.Message != "" {
		text += ": " + e.Message
	} else {
		text += "."
	}
	parts := []string{text}
	for _, comment := range e.Comments {
		parts = append(parts, comment.String())
	}
	return strings.Join(parts, "\n\n")
}
