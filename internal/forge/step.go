package forge

import (
	"context"
	"fmt"
	"time"
)

const (
	KindGitHub  = "github"
	KindForgejo = "forgejo"
)

// HostKind is the kind of forge a host has with no configuration. It is "" for
// any host but github.com, whose kind only config.yaml says.
func HostKind(host string) string {
	if host == GitHubHost {
		return KindGitHub
	}
	return ""
}

// Endpoint is how a run's steps reach a forge.
type Endpoint struct {
	Kind string
	// APIURL is the forge's API root, for a kind that has no fixed one.
	APIURL string
	// TokenLifetime is how long a step token lasts, or 0 when it does not
	// expire.
	TokenLifetime time.Duration
}

// StepHosts are the hosts a run's steps reach for the forge on host. They are
// the host itself and, for GitHub, the hosts its API and downloads live on.
func StepHosts(host string) []string {
	if HostKind(host) == KindGitHub {
		return []string{GitHubHost, "api.github.com", "codeload.github.com", "uploads.github.com"}
	}
	return []string{host}
}

func (r RepoRef) CloneURL() string {
	return fmt.Sprintf("https://%s/%s.git", r.Host, r.Path())
}

// Step is the part of a forge a run's steps use, with the step's own token for
// the job's repository.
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
	// Comment ends the comment with Marker.
	Comment(ctx context.Context, repo RepoRef, number int, body string) error
	// EnsureLabel does nothing when the repository already has the label.
	EnsureLabel(ctx context.Context, repo RepoRef, label Label) error
	AddLabel(ctx context.Context, repo RepoRef, number int, label string) error
	RemoveLabel(ctx context.Context, repo RepoRef, number int, label string) error
	// Assign adds the account with login to those a pull request is assigned
	// to. An account the forge cannot assign there is an error.
	Assign(ctx context.Context, repo RepoRef, number int, login string) error
	PRURL(repo RepoRef, number int) string
	// RawURL is where the browser of someone who can read the repository
	// gets the file at path in commit. Such a file can be a screenshot that a
	// pull request shows.
	RawURL(repo RepoRef, commit, path string) string
}

type PRChange struct {
	// EditPR ignores Head.
	Head string
	// Base is the branch it merges into. Empty means the repository's default
	// branch on create, and no change on edit.
	Base  string
	Title string
	Body  string
}

type BranchPR struct {
	Number   int
	URL      string
	State    PRState
	HeadSHA  string
	Comments []PRComment
	Labels   []string
}

type PRComment struct {
	Body string
	// Hidden means a person hid it, such as GitHub's minimized comments.
	Hidden bool
}

// Color is six hex digits without '#'.
type Label struct {
	Name        string
	Color       string
	Description string
}
