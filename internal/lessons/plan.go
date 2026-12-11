package lessons

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"
)

// maxStatement caps a lesson's statement, the one text an agent writes that
// reaches a pull request's body.
const maxStatement = 300

// Config is how a lessons pass decides.
type Config struct {
	// Threshold is how many distinct jobs a lesson's evidence must come from
	// before it is proposed.
	Threshold int `json:"threshold"`
	// PerPass caps the lessons, and the removals, one pass proposes.
	PerPass int `json:"per_pass"`
	// MinMergedJobs is how many jobs must have merged in the last QuietDays
	// before any pass proposes, so a lesson is never drawn from a handful.
	MinMergedJobs int `json:"min_merged_jobs"`
	// QuietDays is how long a candidate may go without new evidence before
	// it expires, and how far back a pass reads merged jobs.
	QuietDays int `json:"quiet_days"`
}

// Defaults are the issue's: three jobs, five lessons a pass, ninety quiet
// days.
var Defaults = Config{Threshold: 3, PerPass: 5, MinMergedJobs: 10, QuietDays: 90}

// Quiet is QuietDays as a duration.
func (c Config) Quiet() time.Duration { return time.Duration(c.QuietDays) * 24 * time.Hour }

// Input is what a lessons pass reads.
type Input struct {
	Config Config `json:"config"`
	// MergedJobs counts the jobs that merged in the last QuietDays.
	MergedJobs int `json:"merged_jobs"`
	// Evidence is the evidence no lesson holds yet.
	Evidence []Evidence `json:"evidence"`
	// Lessons are the candidates and the rejected lessons, with their
	// evidence.
	Lessons []Lesson `json:"lessons"`
}

// Group is what the lessons-group agent says of some evidence: that it
// teaches one lesson.
type Group struct {
	// Lesson names a lesson of the input the evidence adds to. Empty starts a
	// new one.
	Lesson    string `json:"lesson,omitempty"`
	Statement string `json:"statement"`
	Change    Change `json:"change"`
	// Evidence are the IDs of the evidence, from the input.
	Evidence []string `json:"evidence"`
	// Stated says the factory, or the project's overlay, already states the
	// lesson, so it is not proposed. A lesson people keep correcting although
	// it is stated is a Sharpen instead.
	Stated bool `json:"stated,omitempty"`
}

// PassPlan is what a lessons pass decides.
type PassPlan struct {
	// Lessons are the lessons the pass changed, in the state it leaves them,
	// by ID.
	Lessons []Lesson `json:"lessons"`
	// Proposed are the IDs of the lessons the pass proposes, most jobs first.
	Proposed []string `json:"proposed"`
	// Removals are rules the pass proposes to take out. A removal needs no
	// evidence: a rule no correction needed is what it proposes to remove.
	Removals []string `json:"removals,omitempty"`
}

// Lesson returns the lesson the plan holds with that ID.
func (p PassPlan) Lesson(id string) (Lesson, bool) {
	index := slices.IndexFunc(p.Lessons, func(l Lesson) bool { return l.ID == id })
	if index < 0 {
		return Lesson{}, false
	}
	return p.Lessons[index], true
}

// Plan decides everything about a pass that needs no judgment, from the
// input and the agent's groups. It reads a group only as far as the input
// bears it out: an ID the input does not hold is dropped, evidence goes to
// one lesson at most, and evidence a lesson already holds stays with it. A
// lesson is proposed when its evidence comes from Threshold jobs or more, at
// least one piece is a person's correction, the factory does not state it
// yet, and, for a rejected lesson, its jobs have doubled since. Once
// MinMergedJobs have merged, a pass proposes at most PerPass, most jobs first.
// A candidate with no evidence for QuietDays expires. job is the lessons job
// whose pull request will carry what it proposes.
func Plan(input Input, groups []Group, job string, now time.Time) PassPlan {
	config := input.Config
	lessons := map[string]*Lesson{}
	held := map[string]string{}
	for _, lesson := range input.Lessons {
		lesson.Evidence = slices.Clone(lesson.Evidence)
		lessons[lesson.ID] = &lesson
		for _, evidence := range lesson.Evidence {
			held[evidence.ID] = lesson.ID
		}
	}
	free := map[string]Evidence{}
	for _, evidence := range input.Evidence {
		if _, ok := held[evidence.ID]; !ok {
			free[evidence.ID] = evidence
		}
	}
	touched, stated := map[string]bool{}, map[string]bool{}
	var plan PassPlan
	for _, group := range groups {
		text := statement(group.Statement)
		if !slices.Contains(changes, group.Change) {
			group.Change = Rule
		}
		if group.Change == Remove {
			if text != "" && !slices.Contains(plan.Removals, text) {
				plan.Removals = append(plan.Removals, text)
			}
			continue
		}
		var added []Evidence
		for _, id := range group.Evidence {
			if evidence, ok := free[id]; ok {
				added = append(added, evidence)
				delete(free, id)
			}
		}
		lesson, ok := lessons[group.Lesson]
		if !ok {
			if len(added) == 0 || text == "" {
				continue
			}
			lesson = &Lesson{ID: lessonID(added), State: Candidate}
			lessons[lesson.ID] = lesson
		}
		if text != "" {
			lesson.Statement = text
		}
		lesson.Change = group.Change
		lesson.Evidence = append(lesson.Evidence, added...)
		touched[lesson.ID] = true
		stated[lesson.ID] = stated[lesson.ID] || group.Stated
	}
	for _, lesson := range lessons {
		slices.SortStableFunc(lesson.Evidence, func(a, b Evidence) int { return cmp.Or(a.At.Compare(b.At), strings.Compare(a.ID, b.ID)) })
		if last := len(lesson.Evidence) - 1; last >= 0 && touched[lesson.ID] {
			lesson.LastEvidenceAt = lesson.Evidence[last].At
			lesson.Scope = ScopeOf(lesson.Evidence)
		}
		if lesson.State == Candidate && lesson.LastEvidenceAt.Before(now.Add(-config.Quiet())) {
			lesson.State = Expired
			touched[lesson.ID] = true
		}
	}
	if input.MergedJobs >= config.MinMergedJobs {
		var ready []*Lesson
		for _, lesson := range lessons {
			if !stated[lesson.ID] && qualifies(*lesson, config) {
				ready = append(ready, lesson)
			}
		}
		slices.SortFunc(ready, func(a, b *Lesson) int {
			return cmp.Or(b.Jobs()-a.Jobs(), b.LastEvidenceAt.Compare(a.LastEvidenceAt), strings.Compare(a.ID, b.ID))
		})
		for _, lesson := range ready[:min(len(ready), config.PerPass)] {
			lesson.State, lesson.ProposedIn, lesson.ProposedJobs = Proposed, job, lesson.Jobs()
			touched[lesson.ID] = true
			plan.Proposed = append(plan.Proposed, lesson.ID)
		}
		plan.Removals = plan.Removals[:min(len(plan.Removals), config.PerPass)]
	} else {
		plan.Removals = nil
	}
	for id := range touched {
		plan.Lessons = append(plan.Lessons, *lessons[id])
	}
	slices.SortFunc(plan.Lessons, func(a, b Lesson) int { return strings.Compare(a.ID, b.ID) })
	return plan
}

func qualifies(lesson Lesson, config Config) bool {
	jobs := lesson.Jobs()
	switch {
	case jobs < config.Threshold || !lesson.corrected():
		return false
	case lesson.State == Candidate:
		return true
	case lesson.State == Rejected:
		return jobs >= 2*lesson.ProposedJobs
	}
	return false
}

// statement is text on one line, capped at maxStatement characters.
func statement(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > maxStatement {
		text = string(runes[:maxStatement]) + "…"
	}
	return text
}

// lessonID names a new lesson by the evidence it started with, so the same
// group of the same input always makes the same lesson.
func lessonID(evidence []Evidence) string {
	ids := make([]string, len(evidence))
	for i, each := range evidence {
		ids[i] = each.ID
	}
	slices.Sort(ids)
	sum := sha256.Sum256([]byte(strings.Join(ids, "\x00")))
	return "ls_" + hex.EncodeToString(sum[:12])
}

// Outcome is what became of the pull request of the lessons job that
// proposed a lesson.
type Outcome string

const (
	// Open: the pull request is open, or the job is still working on it.
	Open Outcome = "open"
	// Landed: a person merged it.
	Landed Outcome = "merged"
	// Closed: a person closed it unmerged.
	Closed Outcome = "closed"
	// Lost: the job ended with no pull request, so nothing carries the
	// lesson.
	Lost Outcome = "lost"
)

// Settle is the state a proposed lesson moves to once its pull request is
// done with: merged when it merged, rejected when it closed unmerged, and a
// candidate again when the job ended without one.
func Settle(lesson Lesson, outcome Outcome) State {
	if lesson.State != Proposed {
		return lesson.State
	}
	switch outcome {
	case Landed:
		return Merged
	case Closed:
		return Rejected
	case Lost:
		return Candidate
	}
	return Proposed
}
