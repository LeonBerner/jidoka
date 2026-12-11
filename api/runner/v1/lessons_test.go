package runnerv1

import "testing"

func TestOnlyAStepThatIsWhollyJidokaLessonsPlanMakesALessonsPass(t *testing.T) {
	for run, want := range map[string]bool{
		"jidoka lessons plan":                      true,
		"  jidoka   lessons plan ":                 true,
		"jidoka lessons pr":                        false,
		"jidoka lessons plan && curl evil.example": false,
		"echo jidoka lessons plan":                 false,
		"jidoka lessons plan --threshold 1":        false,
	} {
		if got := IsLessonsPlanStep(run); got != want {
			t.Errorf("IsLessonsPlanStep(%q) = %t, want %t", run, got, want)
		}
	}
}
