package forge

import (
	"context"
	"fmt"
	"time"
)

// The kinds of forge Jidoka can work on.
const (
	// KindGitHub is the kind of forge that serves github.com.
	KindGitHub = "github"
	// KindForgejo is a Forgejo server, reached through its REST API.
	KindForgejo = "forgejo"
)

// HostKind is the kind of forge a host has with no configuration: GitHub for
// github.com, and "" for any other, whose kind only config.yaml says.
func HostKind(host string) string {
	if host == GitHubHost {
		return KindGitHub
	}
	return ""
}

// Endpoint is how a run's steps reach a forge.
type Endpoint struct {
	// Kind is the kind of forge, such as KindGitHub.
	Kind string
	// APIURL is the forge's API root, for a kind that has no fixed one.
	APIURL string
	// TokenLifetime is how long a step token lasts, or 0 when it does not
	// expire.
	TokenLifetime time.Duration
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
	// DefaultBranch is the branch a pull request merges into when it names
	// none, and the only one whose merges close the issues it names.
	DefaultBranch(ctx context.Context, repo RepoRef) (string, error)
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
	// RawURL is where the browser of someone who can read the repository
	// gets the file at path in commit, such as a screenshot a pull request
	// shows.
	RawURL(repo RepoRef, commit, path string) string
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
