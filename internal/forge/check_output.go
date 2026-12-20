package forge

import "errors"

var ErrNoCheckOutput = errors.New("the forge has no output for this check")

var ErrCannotRerun = errors.New("the forge cannot run this check again")

// CheckOutput is what a check printed. The change's own code can write any of
// it, secrets included, so mask it before it goes anywhere.
type CheckOutput struct {
	Summary     string
	Annotations []Annotation
	Step        string
	Log         string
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

type Annotation struct {
	Path    string
	Line    int
	Level   AnnotationLevel
	Message string
}
