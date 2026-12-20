package forge

import "errors"

// ErrNoCheckOutput means the forge has nothing that the check printed.
var ErrNoCheckOutput = errors.New("the forge has no output for this check")

// ErrCannotRerun means the forge cannot run the check again: it has no way
// to, or the check is not one it runs itself.
var ErrCannotRerun = errors.New("the forge cannot run this check again")

// CheckOutput is what a check printed, as the forge keeps it. The change's own
// code can write any of it, secrets included, so mask it before it goes
// anywhere.
type CheckOutput struct {
	// Summary is what the check says of itself.
	Summary     string
	Annotations []Annotation
	// Step is the failed step that Log is from. It is empty when Log is the
	// whole job's.
	Step string
	Log  string
	// Truncated means the start of Log is missing.
	Truncated bool
}

func (o CheckOutput) Empty() bool {
	return o.Summary == "" && len(o.Annotations) == 0 && o.Log == ""
}

type AnnotationLevel string

const (
	AnnotationFailure AnnotationLevel = "failure"
	AnnotationWarning AnnotationLevel = "warning"
	AnnotationNotice  AnnotationLevel = "notice"
)

// Annotation is a message a check left on the change.
type Annotation struct {
	// Path is empty, and Line 0, when the message is about no file.
	Path    string
	Line    int
	Level   AnnotationLevel
	Message string
}
