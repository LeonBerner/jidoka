package forge

import (
	"context"
	"fmt"
)

// KindGitHub is the kind of forge that serves github.com.
const KindGitHub = "github"

// Kind is the kind of forge that serves the repository's host, or "" when
// Jidoka knows none.
func (r RepoRef) Kind() string { return HostKind(r.Host) }

// HostKind is the kind of forge that serves host, or "" when Jidoka knows
// none.
func HostKind(host string) string {
	if host == GitHubHost {
		return KindGitHub
	}
	return ""
}

// StepHosts are the hosts a run's steps reach for the forge on host: the
// host itself and, for GitHub, the hosts its API and downloads live on.
func StepHosts(host string) []string {
	if HostKind(host) == KindGitHub {
		return []string{GitHubHost, "api.github.com", "codeload.github.com", "uploads.github.com"}
	}
	return []string{host}
}

// CloneURL is the https address git clones the repository from.
func (r RepoRef) CloneURL() string {
	return fmt.Sprintf("https://%s/%s.git", r.Host, r.Path())
}

// Step is the part of a forge a run's steps use, with the step's own token
// for the job's repository: cloning it, and opening and annotating the
// pull request on the job's branch.
type Step interface {
	// Clone clones the repository into directory, which must be empty.
	Clone(ctx context.Context, repo RepoRef, directory string) error
	// BranchPR returns the pull request for a branch, with its comments and
	// labels: the open one, or otherwise the newest. It is nil when the branch
	// has none.
	BranchPR(ctx context.Context, repo RepoRef, branch string) (*BranchPR, error)
	// CreatePR opens a ready-for-review pull request and returns its URL.
	CreatePR(ctx context.Context, repo RepoRef, change PRChange) (string, error)
	// EditPR replaces an open pull request's title, body and, when set, base.
	EditPR(ctx context.Context, repo RepoRef, number int, change PRChange) error
	Comment(ctx context.Context, repo RepoRef, number int, body string) error
	// EnsureLabel creates a label on the repository, or does nothing when it
	// already exists.
	EnsureLabel(ctx context.Context, repo RepoRef, label Label) error
	AddLabel(ctx context.Context, repo RepoRef, number int, label string) error
	RemoveLabel(ctx context.Context, repo RepoRef, number int, label string) error
	PRURL(repo RepoRef, number int) string
}

// PRChange is what a step opens or rewrites a pull request with.
type PRChange struct {
	// Head is the branch the pull request merges. EditPR ignores it.
	Head string
	// Base is the branch it merges into. Empty means the repository's default
	// branch on create, and no change on edit.
	Base  string
	Title string
	Body  string
}

// BranchPR is the pull request a step finds on its branch.
type BranchPR struct {
	Number   int
	URL      string
	State    PRState
	HeadSHA  string
	Comments []PRComment
	Labels   []string
}

// PRComment is one comment on a pull request.
type PRComment struct {
	Body string
	// Hidden means a person hid it, such as GitHub's minimized comments.
	Hidden bool
}

// Label is a repository label. Color is six hex digits without '#'.
type Label struct {
	Name        string
	Color       string
	Description string
}
