// Package forge is the seam between Jidoka and the code hosts it works on.
// Nothing outside an adapter knows how a host spells its states or its errors.
package forge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type Forge interface {
	// FindPR returns the pull request from a branch into base: the open one,
	// or otherwise the newest. An empty base is the default branch of the
	// repository. A pull request from the same branch into another base is
	// never found. It is nil when there is none.
	FindPR(ctx context.Context, repo RepoRef, branch, base string) (*PR, error)
	// PRByNumber reads a pull request as FindPR gives it, whatever its base.
	PRByNumber(ctx context.Context, repo RepoRef, number int) (*PR, error)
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
	// RequiredChecks lists the checks that the rules of a pull request's base
	// branch want. A branch with no rules has none. A forge whose rules cannot be
	// read answers an error, never an empty list.
	RequiredChecks(ctx context.Context, repo RepoRef, number int) ([]RequiredCheck, error)
	// UnmetRules says, in words, which reviews and checks the base branch's rules
	// still want of a pull request. It is asked apart from the merge state, which
	// may leave out what Jidoka's own account could bypass. Every forge names
	// each required check with no run (NotRunRule). Where the rules want
	// approvals, one by starter, who had the change made, does not count,
	// though the forge counts it. An empty starter is nobody.
	UnmetRules(ctx context.Context, repo RepoRef, number int, starter Account) ([]string, error)
	// Merge merges a pull request only if its head is still head, and deletes
	// its branch. It returns the commit that landed on the base branch when
	// the host reports it. Where the base branch has a merge queue, Merge puts
	// the pull request in the queue and returns Queued, and the branch stays.
	// A pull request in the queue already is no error. A forge with no merge
	// queue never returns Queued.
	Merge(ctx context.Context, repo RepoRef, number int, head string) (MergeResult, error)
	// DeleteBranch deletes the branch of a merged pull request. A branch
	// already gone, or one that the forge deletes itself on a merge, is no
	// error. A pull request that did not merge and a fork's branch are left
	// alone.
	DeleteBranch(ctx context.Context, repo RepoRef, number int) error
	// Close closes a pull request unmerged and deletes its branch. One
	// already closed has its branch deleted, and a branch already gone is no
	// error. A merged pull request and a fork's branch are left alone.
	Close(ctx context.Context, repo RepoRef, number int) error
	// UpdateBranch merges a pull request's base into its branch. Then the
	// branch's new head has the old head and a commit on the base as its
	// parents.
	UpdateBranch(ctx context.Context, repo RepoRef, number int) error
	Parents(ctx context.Context, repo RepoRef, sha string) ([]string, error)
	// MergedPRs finds the merged pull requests that brought each commit in, by
	// the full SHA of the commit. It finds the commits of a merge, a squash and
	// a rebase. A commit that no pull request of repo brought in, and a commit
	// that the forge does not know, has no entry. A forge that has to search
	// for the pull request can miss an old commit.
	MergedPRs(ctx context.Context, repo RepoRef, commits []string) (map[string][]int, error)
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
	// ReadsAll reports whether the account with account.ID may read the code, the
	// issues and the pull requests of repo. It decides who gets what Jidoka
	// itself can read there. An answer may be a few minutes old. An error means there is no
	// answer, never that the account may not.
	ReadsAll(ctx context.Context, repo RepoRef, account Account) (bool, error)
	// ReadThrough sends one read of repo to the forge as Jidoka's own account.
	// The caller must close the body of the answer. It returns ErrNotARead for
	// what is not a plain read of repo, and ErrNoReadThrough when the forge has a
	// token for ScopeRead instead.
	ReadThrough(ctx context.Context, repo RepoRef, read Read) (*http.Response, error)
	// Blobs reads the commit ref names, a branch or a commit, and the blob ID
	// of each of paths that is a file there. A path with no file, such as a
	// missing one or a directory, is left out of blobs.
	Blobs(ctx context.Context, repo RepoRef, ref string, paths []string) (commit string, blobs map[string]string, err error)
	// BranchExists reports whether repo has a branch with exactly that name.
	// A branch that someone renamed exists only under its new name.
	BranchExists(ctx context.Context, repo RepoRef, name string) (bool, error)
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
	ErrNotARead      = errors.New("only a git fetch and reads of code, issues and pull requests go through Jidoka")
	ErrNoReadThrough = errors.New("the forge has tokens that only read, so Jidoka passes on no reads")
	ErrNoStepToken   = errors.New("the forge mints no step tokens")
	ErrNoIdentity    = errors.New("the forge has no bot identity")
	ErrNoForge       = errors.New("no forge is configured for this host")
	ErrNoFile        = errors.New("the commit has no such file")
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

func (fs Forges) PRURL(repo string, number int) string {
	f, ref, err := fs.Resolve(repo)
	if err != nil || number <= 0 {
		return ""
	}
	return f.PRURL(ref, number)
}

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
	// Head is the branch that the pull request merges from. It is empty for
	// the pull request of a fork, because anyone can give a branch of a fork
	// the name of a branch here.
	Head string
	// Closed means closed without merging.
	Closed    bool
	Merged    bool
	MergeSHA  string
	ChangedAt time.Time
	OpenedAt  time.Time
	// UpdatedAt moves with every text that ReviewComments reads.
	UpdatedAt time.Time
}

type MergeState string

const (
	MergeReady MergeState = "ready"
	// MergeBlocked means the host may refuse a merge for its own reasons. Jidoka
	// still asks, so the person reads the host's answer.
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
	// Queued means the pull request is open and waits in the base branch's
	// merge queue.
	Queued bool
	// MergeSHA is the commit that landed on the base branch, when the pull
	// request merged and the forge reports it. A merge queue lands a commit
	// of its own, which is not HeadSHA.
	MergeSHA string
}

// MergeResult is what Merge did. Queued means the pull request waits in the
// merge queue and did not merge yet. MergeSHA is empty then.
type MergeResult struct {
	Queued   bool
	MergeSHA string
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
	SHA     string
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

// Read is one read that somebody sends through Jidoka.
type Read struct {
	// Git means a request of git's HTTP protocol. Any other read is one of the
	// forge's API.
	Git    bool
	Method string
	// Path is what comes after the repository, not escaped, such as info/refs
	// or pulls/3.
	Path   string
	Query  url.Values
	Header http.Header
	Body   io.Reader
}

type TokenScope string

const (
	ScopeJob TokenScope = "job"
	// ScopeRead changes nothing. A run's agents get it, so the forge refuses a
	// push or a comment in whatever way an agent makes it.
	ScopeRead     TokenScope = "read"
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

const OwnApproval = "it needs an approval by someone other than the person who started the job"

// At least one approval is wanted whatever required says, since a forge may
// not tell.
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
