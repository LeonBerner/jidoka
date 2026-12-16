// Package forge is the seam between Jidoka and the code hosts it works on.
// Every pull request, issue, comment, label, token and web link the control
// plane needs goes through a Forge, so nothing outside an adapter knows how a
// host spells its states or its errors.
package forge

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Forge is one code host, such as GitHub.
type Forge interface {
	// FindPR returns the pull request for a branch: the open one, or
	// otherwise the newest. It is nil when the branch has none.
	FindPR(ctx context.Context, repo RepoRef, branch string) (*PR, error)
	// PullRequest reads a pull request's state, head commit and merge state.
	PullRequest(ctx context.Context, repo RepoRef, number int) (PullRequest, error)
	// Checks lists the checks on a pull request's head commit.
	Checks(ctx context.Context, repo RepoRef, number int) ([]Check, error)
	// UnmetRules says, in words, which reviews and checks the base branch's rules
	// still want of a pull request. It is asked apart from the merge state, which
	// may leave out what Jidoka's own account could bypass. A forge that never
	// merges past its rules, whoever asks, returns none.
	UnmetRules(ctx context.Context, repo RepoRef, number int) ([]string, error)
	// Merge merges a pull request only if its head is still head, deletes
	// its branch, and returns the commit landed on the base branch when the
	// host reports it.
	Merge(ctx context.Context, repo RepoRef, number int, head string) (string, error)
	// Close closes a pull request unmerged and deletes its branch. One
	// already closed has its branch deleted, and a branch already gone is no
	// error. A merged pull request and a fork's branch are left alone.
	Close(ctx context.Context, repo RepoRef, number int) error
	// UpdateBranch merges a pull request's base into its branch, so the
	// branch's new head has the old head and a commit on the base as its
	// parents.
	UpdateBranch(ctx context.Context, repo RepoRef, number int) error
	// Parents lists a commit's parents.
	Parents(ctx context.Context, repo RepoRef, sha string) ([]string, error)
	// OnBase reports whether a pull request's base branch holds a commit:
	// whether it is the branch's head or one of its ancestors.
	OnBase(ctx context.Context, repo RepoRef, number int, sha string) (bool, error)
	// PullDiff is a pull request's change as a unified diff, as the forge
	// computes it against the base. A diff too large to read whole is an
	// error, never a truncated diff.
	PullDiff(ctx context.Context, repo RepoRef, number int) (string, error)
	// Reviews lists a pull request's submitted reviews, oldest first.
	Reviews(ctx context.Context, repo RepoRef, number int) ([]Review, error)
	// ReviewComments lists what was written on a pull request, oldest first:
	// the text of each submitted review, each comment on a line of its diff
	// and each comment on the pull request itself. Empty texts and drafts
	// only their author sees are left out.
	ReviewComments(ctx context.Context, repo RepoRef, number int) ([]ReviewComment, error)
	// PullCommits lists a pull request's commits, oldest first.
	PullCommits(ctx context.Context, repo RepoRef, number int) ([]Commit, error)
	// Comment adds a comment to an issue or pull request, ending with Marker.
	Comment(ctx context.Context, repo RepoRef, number int, body string) error
	AddLabel(ctx context.Context, repo RepoRef, number int, label string) error
	RemoveLabel(ctx context.Context, repo RepoRef, number int, label string) error
	// Issue reads an issue. A pull request reads with IsPR set.
	Issue(ctx context.Context, repo RepoRef, number int) (Issue, error)
	// Access reads the repository's default branch, whether it is protected,
	// and whether Jidoka's login administers it.
	Access(ctx context.Context, repo RepoRef) (Access, error)
	// Permission reads what an account may do to repo. The account is the one
	// with account.ID; its Login may be an old one. An error means the forge
	// gave no answer, never that the account may do nothing. An answer may be
	// a few minutes old.
	Permission(ctx context.Context, repo RepoRef, account Account) (Permission, error)
	// Blobs reads the commit ref names, a branch or a commit, and the blob ID
	// of each of paths that is a file there. A path with no file, such as a
	// missing one or a directory, is left out of blobs.
	Blobs(ctx context.Context, repo RepoRef, ref string, paths []string) (commit string, blobs map[string]string, err error)
	// File reads a file at a commit. It returns ErrNoFile when the commit has
	// no file at path.
	File(ctx context.Context, repo RepoRef, commit, path string) ([]byte, error)
	// StepToken mints a short-lived token for one repository, for a run's
	// steps. It returns ErrNoStepToken when runs use the runner's own
	// credentials instead.
	StepToken(ctx context.Context, repo RepoRef) (string, error)
	// Identity is the bot account runs commit as. It returns ErrNoIdentity
	// when runs commit as the configured handle instead.
	Identity(ctx context.Context) (Identity, error)
	// Account finds the account that has login now. It returns ErrNoAccount
	// when the forge has none.
	Account(ctx context.Context, login string) (Account, error)
	// AccountByID finds the account with that ID under the login it has now,
	// to follow a rename. It returns ErrNoAccount when the forge has none.
	AccountByID(ctx context.Context, id string) (Account, error)
	// Endpoint is how a run's steps reach the forge.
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
	// ErrNoForge means no configured forge serves a repository's host.
	ErrNoForge = errors.New("no forge is configured for this host")
	// ErrNoFile means a commit has no file at a path.
	ErrNoFile = errors.New("the commit has no such file")
)

// Forges finds the forge for a repository by its host.
type Forges map[string]Forge

// For returns the forge that serves repo's host.
func (fs Forges) For(repo RepoRef) (Forge, error) {
	if f, ok := fs[repo.Host]; ok && f != nil {
		return f, nil
	}
	return nil, fmt.Errorf("%s: %w", repo, ErrNoForge)
}

// Resolve parses a stored repository name and finds its forge.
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

// PRState is whether a pull request is open, merged or closed unmerged.
type PRState string

const (
	PROpen   PRState = "open"
	PRClosed PRState = "closed"
	PRMerged PRState = "merged"
)

// PR is the pull request found for a branch.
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

// MergeState is what the host says about merging a pull request's branch.
type MergeState string

const (
	// MergeReady means nothing stops a merge once checks pass.
	MergeReady MergeState = "ready"
	// MergeBlocked means the host may refuse a merge for its own reasons,
	// such as a required review. Jidoka still asks, so the person reads the
	// host's answer.
	MergeBlocked MergeState = "blocked"
	// MergeBehind means the branch is behind its base and must be updated.
	MergeBehind MergeState = "behind"
	// MergeConflicting means the branch conflicts with its base.
	MergeConflicting MergeState = "conflicting"
	// MergeUnknown means the host is still working it out.
	MergeUnknown MergeState = "unknown"
)

// PullRequest is one pull request as the host reports it.
type PullRequest struct {
	Number     int
	URL        string
	State      PRState
	MergeState MergeState
	HeadSHA    string
}

// CheckState is where one check on a commit stands.
type CheckState string

const (
	CheckPass      CheckState = "pass"
	CheckFail      CheckState = "fail"
	CheckPending   CheckState = "pending"
	CheckSkipped   CheckState = "skipped"
	CheckCancelled CheckState = "cancelled"
)

// Check is one check on a pull request's head commit.
type Check struct {
	Name  string
	State CheckState
	Link  string
}

// Review is one submitted review of a pull request.
type Review struct {
	Login       string
	Bot         bool
	SubmittedAt time.Time
}

// Commit is one commit of a pull request.
type Commit struct {
	SHA string
	// Login is the forge account of the commit's author, and empty when the
	// forge matched the author to none.
	Login string
	Bot   bool
	// At is when it was committed.
	At      time.Time
	Message string
	// URL links to the commit on the forge.
	URL string
}

// Issue is an issue's title and text.
type Issue struct {
	Title string
	Body  string
	// IsPR is true when the number belongs to a pull request.
	IsPR bool
}

// Access is what Jidoka's login may do on a repository.
type Access struct {
	DefaultBranch string
	Protected     bool
	// Admin means the login can change settings, and so get around branch
	// protection.
	Admin bool
}

// Identity is the name and email runs commit as.
type Identity struct {
	Name  string
	Email string
}
