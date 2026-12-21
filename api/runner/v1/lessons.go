package runnerv1

import "strings"

const (
	// LessonsInputFile is where a lessons pass's run finds its input: the
	// evidence and the lessons the control plane keeps, as JSON. It is one of
	// the run's Files, among the prompts, so no step can change it.
	LessonsInputFile = "prompts/lessons-input.json"
	// LessonGroupsFile is the control file in which a lessons pass's agent
	// groups the evidence into lessons. The runner reports it as
	// Completion.LessonGroups.
	LessonGroupsFile = "lessons-groups.json"
)

// IsLessonsPlanStep reports whether a step's whole command is jidoka lessons
// plan. Such a step makes its pipeline a lessons pass. Its runs carry
// LessonsInputFile, and the control plane records the groups they report.
func IsLessonsPlanStep(run string) bool {
	return strings.Join(strings.Fields(run), " ") == "jidoka lessons plan"
}
