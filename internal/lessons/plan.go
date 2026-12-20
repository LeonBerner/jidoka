package lessons

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"
)

const maxStatement = 300

type Config struct {
	Threshold     int `json:"threshold"`
	PerPass       int `json:"per_pass"`
	MinMergedJobs int `json:"min_merged_jobs"`
	// QuietDays is also how far back a pass reads merged jobs.
	QuietDays int `json:"quiet_days"`
}

var Defaults = Config{Threshold: 3, PerPass: 5, MinMergedJobs: 10, QuietDays: 90}

func (c Config) Quiet() time.Duration { return time.Duration(c.QuietDays) * 24 * time.Hour }

type Input struct {
	Config     Config     `json:"config"`
	MergedJobs int        `json:"merged_jobs"`
	Evidence   []Evidence `json:"evidence"`
	Lessons    []Lesson   `json:"lessons"`
}

type Group struct {
	Lesson    string   `json:"lesson,omitempty"`
	Statement string   `json:"statement"`
	Change    Change   `json:"change"`
	Evidence  []string `json:"evidence"`
	Stated    bool     `json:"stated,omitempty"`
}

type PassPlan struct {
	Lessons  []Lesson `json:"lessons"`
	Proposed []string `json:"proposed"`
	Removals []string `json:"removals,omitempty"`
}

func (p PassPlan) Lesson(id string) (Lesson, bool) {
	index := slices.IndexFunc(p.Lessons, func(l Lesson) bool { return l.ID == id })
	if index < 0 {
		return Lesson{}, false
	}
	return p.Lessons[index], true
}

// Plan does not trust the agent's groups: it drops an ID that the input does
// not hold.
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

func statement(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > maxStatement {
		text = string(runes[:maxStatement]) + "…"
	}
	return text
}

// lessonID must give the same ID for the same evidence.
func lessonID(evidence []Evidence) string {
	ids := make([]string, len(evidence))
	for i, each := range evidence {
		ids[i] = each.ID
	}
	slices.Sort(ids)
	sum := sha256.Sum256([]byte(strings.Join(ids, "\x00")))
	return "ls_" + hex.EncodeToString(sum[:12])
}

type Outcome string

const (
	Open   Outcome = "open"
	Landed Outcome = "merged"
	Closed Outcome = "closed"
	Lost   Outcome = "lost"
)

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
