// Package forge is the seam between Jidoka and the code hosts it works on.
// Every pull request, issue, comment, label, token and web link that the
// control plane needs goes through a Forge. As a result, nothing outside an
// adapter knows how a host spells its states or its errors.
package forge

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type Forge interface {
	// FindPR returns the pull request for a branch: the open one, or
	// otherwise the newest. It is nil when the branch has none.
	FindPR(ctx context.Context, repo RepoRef, branch string) (*PR, error)
	PullRequest(ctx context.Context, repo RepoRef, number int) (PullRequest, error)
	Checks(ctx context.Context, repo RepoRef, number int) ([]Check, error)
	// CheckOutput reads what a check of a pull request's head printed, named
	// by its Name and Link. It returns ErrNoCheckOutput when the forge has
	// nothing. Any other error may come with the part that was read.
	CheckOutput(ctx context.Context, repo RepoRef, number int, check Check) (CheckOutput, error)
	// RerunCheck runs a failed or cancelled check of a pull request's head
	// again, at the same head, named by its Name and Link. It changes no code.
	// A forge, or a check, it cannot run again answers ErrCannotRerun.
	RerunCheck(ctx context.Context, repo RepoRef, number int, check Check) error
	// UnmetRules says, in words, which reviews and checks the base branch's rules
	// still want of a pull request. It is asked apart from the merge state, which
	// may leave out what Jidoka's own account could bypass. A forge that never
	// merges past its rules, whoever asks, names only what it would let pass.
	// Where the rules want approvals, one by starter, who had the change made,
	// does not count, though the forge counts it. An empty starter is nobody.
	UnmetRules(ctx context.Context, repo RepoRef, number int, starter Account) ([]string, error)
	// Merge merges a pull request only if its head is still head, and deletes
	// its branch. It returns the commit that landed on the base branch when
	// the host reports it.
	Merge(ctx context.Context, repo RepoRef, number int, head string) (string, error)
	// Close closes a pull request unmerged and deletes its branch. One
	// already closed has its branch deleted, and a branch already gone is no
	// error. A merged pull request and a fork's branch are left alone.
	Close(ctx context.Context, repo RepoRef, number int) error
	// UpdateBranch merges a pull request's base into its branch. Then the
	// branch's new head has the old head and a commit on the base as its
	// parents.
	UpdateBranch(ctx context.Context, repo RepoRef, number int) error
	Parents(ctx context.Context, repo RepoRef, sha string) ([]string, error)
	// OnBase is also true when sha is the base branch's head.
	OnBase(ctx context.Context, repo RepoRef, number int, sha string) (bool, error)
	// PullDiff is a pull request's change as a unified diff, as the forge
	// computes it against the base. A diff too large to read whole is an
	// error, never a truncated diff.
	PullDiff(ctx context.Context, repo RepoRef, number int) (string, error)
	// Reviews lists the submitted reviews, oldest first.
	Reviews(ctx context.Context, repo RepoRef, number int) ([]Review, error)
	// ReviewComments lists what was written on a pull request, oldest first.
	// That is the text of each submitted review, each comment on a line of its
	// diff and each comment on the pull request itself. Empty texts and drafts
	// only their author sees are left out.
	ReviewComments(ctx context.Context, repo RepoRef, number int) ([]ReviewComment, error)
	// PullCommits lists the commits, oldest first.
	PullCommits(ctx context.Context, repo RepoRef, number int) ([]Commit, error)
	// Comment ends the comment with Marker.
	Comment(ctx context.Context, repo RepoRef, number int, body string) error
	AddLabel(ctx context.Context, repo RepoRef, number int, label string) error
	RemoveLabel(ctx context.Context, repo RepoRef, number int, label string) error
	// A pull request reads with IsPR set.
	Issue(ctx context.Context, repo RepoRef, number int) (Issue, error)
	Access(ctx context.Context, repo RepoRef) (Access, error)
	// Permission reads what an account may do to repo. The account is the one
	// with account.ID. Its Login may be an old one. An error means the forge
	// gave no answer, never that the account may do nothing. An answer may be
	// a few minutes old.
	Permission(ctx context.Context, repo RepoRef, account Account) (Permission, error)
	// Reads reports whether the account with account.ID may read repo, to show
	// it what Jidoka keeps of the repository. An answer may be an hour old, and
	// two while the forge does not answer, so never decide a write by it. An
	// error means there is no answer, never that the account may not.
	Reads(ctx context.Context, repo RepoRef, account Account) (bool, error)
	// Blobs reads the commit ref names, a branch or a commit, and the blob ID
	// of each of paths that is a file there. A path with no file, such as a
	// missing one or a directory, is left out of blobs.
	Blobs(ctx context.Context, repo RepoRef, ref string, paths []string) (commit string, blobs map[string]string, err error)
	// File reads a file at a commit. It returns ErrNoFile when the commit has
	// no file at path.
	File(ctx context.Context, repo RepoRef, commit, path string) ([]byte, error)
	// StepToken mints a short-lived token for one repository, for a run's
	// steps, which can do what scope says. A forge that cannot narrow its token
	// gives the one it has for ScopeJob and ScopeReadCode. It returns
	// ErrNoStepToken for ScopeRead, so an agent is never told a token reads
	// only when it writes. It returns ErrNoStepToken when runs use the runner's
	// own credentials instead.
	StepToken(ctx context.Context, repo RepoRef, scope TokenScope) (string, error)
	// ReadToken mints one short-lived token that reads the code of every one of
	// repos, and nothing else. The repos have one host and owner. As a result,
	// a run that reads many repositories of an owner needs one token and not
	// one for each.
	// It answers as StepToken does where the forge cannot narrow a token or
	// mints none.
	ReadToken(ctx context.Context, repos []RepoRef) (string, error)
	// Identity is the bot account runs commit as. It returns ErrNoIdentity
	// when runs commit as the configured handle instead.
	Identity(ctx context.Context) (Identity, error)
	// Account finds the account that has login now. It returns ErrNoAccount
	// when the forge has none.
	Account(ctx context.Context, login string) (Account, error)
	// AccountByID finds the account with that ID under the login it has now,
	// to follow a rename. It returns ErrNoAccount when the forge has none.
	AccountByID(ctx context.Context, id string) (Account, error)
	// Credit is how commits and pull requests on repo name the account with
	// account.ID. It gives the login that the account has now, and the
	// no-reply address by which the forge links a commit to it. It never gives
	// the person's own address. It returns
	// ErrNoAccount when the forge has none.
	Credit(ctx context.Context, repo RepoRef, account Account) (Identity, error)
	Endpoint() Endpoint
	PRURL(repo RepoRef, number int) string
	IssueURL(repo RepoRef, number int) string
}

var (
	// ErrNoStepToken means the forge mints no tokens, so a run uses the
	// runner's own credentials.
	ErrNoStepToken = errors.New("the forge mints no step tokens")
	// ErrNoIdentity means the forge has no bot account of its own.
	ErrNoIdentity = errors.New("the forge has no bot identity")
	ErrNoForge    = errors.New("no forge is configured for this host")
	ErrNoFile     = errors.New("the commit has no such file")
)

type Forges map[string]Forge

func (fs Forges) For(repo RepoRef) (Forge, error) {
	if f, ok := fs[repo.Host]; ok && f != nil {
		return f, nil
	}
	return nil, fmt.Errorf("%s: %w", repo, ErrNoForge)
}

func (fs Forges) Resolve(repo string) (Forge, RepoRef, error) {
	ref, err := ParseRepo(repo)
	if err != nil {
		return nil, RepoRef{}, err
	}
	f, err := fs.For(ref)
	return f, ref, err
}

// PRURL links to a pull request, or is empty when repo names no configured
// forge or number is not a pull request.
func (fs Forges) PRURL(repo string, number int) string {
	f, ref, err := fs.Resolve(repo)
	if err != nil || number <= 0 {
		return ""
	}
	return f.PRURL(ref, number)
}

// IssueURL links to an issue, or is empty when repo names no configured forge.
func (fs Forges) IssueURL(repo string, number int) string {
	f, ref, err := fs.Resolve(repo)
	if err != nil || number <= 0 {
		return ""
	}
	return f.IssueURL(ref, number)
}

type PRState string

const (
	PROpen   PRState = "open"
	PRClosed PRState = "closed"
	PRMerged PRState = "merged"
)

type PR struct {
	Number int
	// Closed means closed without merging.
	Closed bool
	Merged bool
	// MergeSHA is the commit landed on the base branch when Merged is true.
	MergeSHA string
	// ChangedAt is when it merged or closed, if the host said.
	ChangedAt time.Time
	// OpenedAt is when it was opened, if the host said.
	OpenedAt time.Time
	// UpdatedAt is when anything on it last changed, if the host said. Every
	// text ReviewComments reads moves it.
	UpdatedAt time.Time
}

type MergeState string

const (
	// MergeReady means nothing stops a merge once checks pass.
	MergeReady MergeState = "ready"
	// MergeBlocked means the host may refuse a merge for its own reasons,
	// such as a required review. Jidoka still asks, so the person reads the
	// host's answer.
	MergeBlocked     MergeState = "blocked"
	MergeBehind      MergeState = "behind"
	MergeConflicting MergeState = "conflicting"
	MergeUnknown     MergeState = "unknown"
)

type PullRequest struct {
	Number     int
	URL        string
	State      PRState
	MergeState MergeState
	HeadSHA    string
}

type CheckState string

const (
	CheckPass      CheckState = "pass"
	CheckFail      CheckState = "fail"
	CheckPending   CheckState = "pending"
	CheckSkipped   CheckState = "skipped"
	CheckCancelled CheckState = "cancelled"
)

type Check struct {
	Name  string
	State CheckState
	Link  string
}

type Review struct {
	Login       string
	Bot         bool
	SubmittedAt time.Time
}

type Commit struct {
	SHA string
	// Login is empty when the forge matched the commit's author to no account.
	Login   string
	Bot     bool
	At      time.Time
	Message string
	URL     string
}

type Issue struct {
	Title string
	Body  string
	IsPR  bool
}

// TokenScope is what a step token may do.
type TokenScope string

const (
	// ScopeJob is what a job needs in its own repository: push, open pull
	// requests, comment and read checks.
	ScopeJob TokenScope = "job"
	// ScopeRead reads what ScopeJob may change, and changes nothing: the code,
	// pull requests, issues, checks and their logs. A run's agents get it, so
	// the forge refuses a push or a comment in whatever way an agent makes it.
	ScopeRead TokenScope = "read"
	// ScopeReadCode only reads the repository's code.
	ScopeReadCode TokenScope = "read_code"
)

type Access struct {
	DefaultBranch string
	// Private means not everyone can read the repository. One open to a whole
	// company or owner alone is private too.
	Private   bool
	Protected bool
	// Admin means the login can change settings, and so get around branch
	// protection.
	Admin bool
}

type Identity struct {
	Name  string
	Email string
}

// OwnApproval is the unmet rule of a pull request whose required approvals are
// met only with one by the person who started its job.
const OwnApproval = "it needs an approval by someone other than the person who started the job"

// NeedsOtherApproval reports whether a pull request that meets its rules does so
// only because starter approved it. by are the IDs of the accounts whose
// approvals count, and required how many the rules want. At least one is wanted
// whatever required says, since a forge may not tell.
func NeedsOtherApproval(by []string, required int, starter Account) bool {
	others := map[string]bool{}
	own := false
	for _, id := range by {
		if id == starter.ID {
			own = true
		} else if id != "" {
			others[id] = true
		}
	}
	return own && len(others) < max(required, 1)
}
