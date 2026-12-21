// Package lessons turns the corrections people make on merged jobs into
// lessons for the factory.
package lessons

import (
	"slices"
	"time"
)

type Kind string

const (
	Comment  Kind = "comment"
	Reply    Kind = "reply"
	Commit   Kind = "commit"
	Struggle Kind = "run"
)

type Evidence struct {
	// ID is the same each time the same correction is read.
	ID     string    `json:"id"`
	JobID  string    `json:"job_id"`
	Repo   string    `json:"repo"`
	PRURL  string    `json:"pr_url"`
	URL    string    `json:"url,omitempty"`
	Author string    `json:"author,omitempty"`
	At     time.Time `json:"at"`
	Kind   Kind      `json:"kind"`
	// Quote has its secrets masked and its length capped.
	Quote string `json:"quote"`
}

type State string

const (
	Candidate State = "candidate"
	Proposed  State = "proposed"
	Merged    State = "merged"
	Rejected  State = "rejected"
	Expired   State = "expired"
)

type Change string

const (
	Rule    Change = "rule"
	Skill   Change = "skill"
	Check   Change = "check"
	Sharpen Change = "sharpen"
	Remove  Change = "remove"
)

var changes = []Change{Rule, Skill, Check, Sharpen, Remove}

type Lesson struct {
	ID             string     `json:"id"`
	Statement      string     `json:"statement"`
	Change         Change     `json:"change"`
	State          State      `json:"state"`
	Scope          string     `json:"scope,omitempty"`
	Evidence       []Evidence `json:"evidence"`
	ProposedIn     string     `json:"proposed_in,omitempty"`
	ProposedJobs   int        `json:"proposed_jobs,omitempty"`
	LastEvidenceAt time.Time  `json:"last_evidence_at"`
}

func (l Lesson) Jobs() int {
	jobs := map[string]bool{}
	for _, evidence := range l.Evidence {
		jobs[evidence.JobID] = true
	}
	return len(jobs)
}

func (l Lesson) corrected() bool {
	return slices.ContainsFunc(l.Evidence, func(e Evidence) bool { return e.Kind != Struggle })
}

func ScopeOf(evidence []Evidence) string {
	scope := ""
	for _, each := range evidence {
		switch {
		case scope == "":
			scope = each.Repo
		case each.Repo != scope:
			return ""
		}
	}
	return scope
}

func (l Lesson) Root() string {
	if l.Scope == "" {
		return "factory/"
	}
	return "factory/projects/" + l.Scope + "/"
}
