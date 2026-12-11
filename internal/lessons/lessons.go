// Package lessons turns the corrections people make on merged jobs into
// lessons for the factory. A lesson keeps every piece of its evidence, and
// reaches the factory only as a pull request a person reviews. The package is
// pure: the engine reads the facts and the forge, the lessons store keeps
// what Plan decides, and the lessons pass's steps write and propose.
package lessons

import (
	"slices"
	"time"
)

// Kind is what a piece of evidence is.
type Kind string

const (
	// Comment is a comment a person left on a job's pull request, which a
	// commit or a run followed before it merged.
	Comment Kind = "comment"
	// Reply is a reply a person left in a job's log, which a commit or a run
	// followed before it merged.
	Reply Kind = "reply"
	// Commit is a commit a person pushed onto a job's branch.
	Commit Kind = "commit"
	// Struggle is what a job's runs went through: failed runs and PR Steward
	// fix runs. It supports a lesson and never makes one qualify alone, since
	// a struggle shows that something was hard, not what the right rule is.
	Struggle Kind = "run"
)

// Evidence is one correction, or one struggle, on one merged job.
type Evidence struct {
	// ID is the same each time the same correction is read, so reading a
	// job twice never counts it twice.
	ID    string `json:"id"`
	JobID string `json:"job_id"`
	// Repo is the job's repository, as jobs store it.
	Repo  string `json:"repo"`
	PRURL string `json:"pr_url"`
	// URL links to the comment or commit, when it has a link of its own.
	URL    string    `json:"url,omitempty"`
	Author string    `json:"author,omitempty"`
	At     time.Time `json:"at"`
	Kind   Kind      `json:"kind"`
	// Quote is the correction's text, with secrets masked and its length
	// capped: a comment's or reply's text, a commit's message, or what the
	// runs went through.
	Quote string `json:"quote"`
}

// State is where a lesson stands.
type State string

const (
	// Candidate gathers evidence until it qualifies or goes quiet.
	Candidate State = "candidate"
	// Proposed is in an open pull request of the lessons pass that planned
	// it.
	Proposed State = "proposed"
	// Merged landed in the factory.
	Merged State = "merged"
	// Rejected was in a pull request a person closed unmerged. It is proposed
	// again only once its evidence has doubled.
	Rejected State = "rejected"
	// Expired had no new evidence for Config.Quiet.
	Expired State = "expired"
)

// Change is what a lesson asks of the factory.
type Change string

const (
	Rule    Change = "rule"
	Skill   Change = "skill"
	Check   Change = "check"
	Sharpen Change = "sharpen"
	Remove  Change = "remove"
)

var changes = []Change{Rule, Skill, Check, Sharpen, Remove}

// Lesson is one thing people keep correcting, with every piece of evidence
// for it.
type Lesson struct {
	ID        string `json:"id"`
	Statement string `json:"statement"`
	Change    Change `json:"change"`
	State     State  `json:"state"`
	// Scope is the one repository all of the lesson's evidence comes from,
	// or empty when it comes from two or more: a shared lesson.
	Scope    string     `json:"scope,omitempty"`
	Evidence []Evidence `json:"evidence"`
	// ProposedIn is the lessons job whose pull request carries the lesson,
	// or last carried it.
	ProposedIn string `json:"proposed_in,omitempty"`
	// ProposedJobs is how many jobs the lesson's evidence came from when it
	// was last proposed.
	ProposedJobs   int       `json:"proposed_jobs,omitempty"`
	LastEvidenceAt time.Time `json:"last_evidence_at"`
}

// Jobs counts the distinct jobs the lesson's evidence comes from.
func (l Lesson) Jobs() int {
	jobs := map[string]bool{}
	for _, evidence := range l.Evidence {
		jobs[evidence.JobID] = true
	}
	return len(jobs)
}

// corrected reports whether a person corrected the agent at least once, as
// against the runs only struggling.
func (l Lesson) corrected() bool {
	return slices.ContainsFunc(l.Evidence, func(e Evidence) bool { return e.Kind != Struggle })
}

// ScopeOf is the one repository all of evidence comes from, or empty when it
// comes from two or more.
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

// Root is the folder of the factory repository the lesson's change goes in:
// factory/ for a shared lesson, and the project's overlay,
// factory/projects/<repo>/, for a project's.
func (l Lesson) Root() string {
	if l.Scope == "" {
		return "factory/"
	}
	return "factory/projects/" + l.Scope + "/"
}
