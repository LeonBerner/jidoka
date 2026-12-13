package forgejo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// Step is a Forgejo server as a run's steps see it: its API with the step's
// own token, and git for cloning.
type Step struct {
	client *client
}

var _ forge.Step = (*Step)(nil)

// NewStep returns the Forgejo server at apiURL for a step. Every request uses
// token.
func NewStep(apiURL, token string) *Step {
	return &Step{client: newClient(apiURL, token)}
}

// Clone clones from the clone_url Forgejo gives. The step's git credential
// helper gives git the token for https://<host>/<owner>/<name>.
func (s *Step) Clone(ctx context.Context, repo forge.RepoRef, directory string) error {
	settings, err := s.client.repository(ctx, repo)
	if err != nil {
		return err
	}
	if settings.CloneURL == "" {
		return fmt.Errorf("no clone URL from Forgejo for %s", repo.Path())
	}
	var stderr bytes.Buffer
	command := exec.CommandContext(ctx, "git", "clone", "--quiet", "--", settings.CloneURL, directory)
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return errors.New(detail)
		}
		return err
	}
	return nil
}

func (s *Step) BranchPR(ctx context.Context, repo forge.RepoRef, branch string) (*forge.BranchPR, error) {
	found, err := s.client.branchPull(ctx, repo, branch)
	if err != nil || found == nil {
		return nil, err
	}
	// Forgejo sends every comment on an issue in one answer, whatever page
	// it is asked for.
	var comments []comment
	if err := s.client.do(ctx, http.MethodGet, fmt.Sprintf("%s/issues/%d/comments", repoPath(repo), found.Number), nil, nil, &comments); err != nil {
		return nil, err
	}
	pr := &forge.BranchPR{Number: found.Number, URL: found.URL, State: found.state(), HeadSHA: found.Head.SHA}
	for _, comment := range comments {
		pr.Comments = append(pr.Comments, forge.PRComment{Body: comment.Body})
	}
	for _, label := range found.Labels {
		pr.Labels = append(pr.Labels, label.Name)
	}
	return pr, nil
}

func (s *Step) DefaultBranch(ctx context.Context, repo forge.RepoRef) (string, error) {
	settings, err := s.client.repository(ctx, repo)
	if err != nil {
		return "", err
	}
	if settings.DefaultBranch == "" {
		return "", fmt.Errorf("%s names no default branch", repo)
	}
	return settings.DefaultBranch, nil
}

func (s *Step) CreatePR(ctx context.Context, repo forge.RepoRef, change forge.PRChange) (string, error) {
	base := change.Base
	if base == "" {
		settings, err := s.client.repository(ctx, repo)
		if err != nil {
			return "", err
		}
		base = settings.DefaultBranch
	}
	var created pull
	request := map[string]string{"head": change.Head, "base": base, "title": change.Title, "body": change.Body}
	if err := s.client.do(ctx, http.MethodPost, repoPath(repo)+"/pulls", nil, request, &created); err != nil {
		return "", err
	}
	return created.URL, nil
}

func (s *Step) EditPR(ctx context.Context, repo forge.RepoRef, number int, change forge.PRChange) error {
	request := map[string]string{"title": change.Title, "body": change.Body}
	if change.Base != "" {
		request["base"] = change.Base
	}
	return s.client.do(ctx, http.MethodPatch, fmt.Sprintf("%s/pulls/%d", repoPath(repo), number), nil, request, nil)
}

func (s *Step) Comment(ctx context.Context, repo forge.RepoRef, number int, body string) error {
	return s.client.comment(ctx, repo, number, body)
}

// EnsureLabel creates the label unless the repository has one by its name.
// Forgejo allows two labels with one name, so it looks first.
func (s *Step) EnsureLabel(ctx context.Context, repo forge.RepoRef, wanted forge.Label) error {
	named := func(found label) bool { return found.Name == wanted.Name }
	labels, err := list(ctx, s.client, repoPath(repo)+"/labels", nil, 0, named)
	if err != nil {
		return err
	}
	for _, found := range labels {
		if named(found) {
			return nil
		}
	}
	request := map[string]string{"name": wanted.Name, "color": "#" + wanted.Color, "description": wanted.Description}
	return s.client.do(ctx, http.MethodPost, repoPath(repo)+"/labels", nil, request, nil)
}

func (s *Step) AddLabel(ctx context.Context, repo forge.RepoRef, number int, label string) error {
	return s.client.addLabel(ctx, repo, number, label)
}

func (s *Step) RemoveLabel(ctx context.Context, repo forge.RepoRef, number int, label string) error {
	return s.client.removeLabel(ctx, repo, number, label)
}

func (s *Step) PRURL(repo forge.RepoRef, number int) string { return prURL(repo, number) }

func (s *Step) RawURL(repo forge.RepoRef, commit, path string) string {
	return fmt.Sprintf("https://%s/%s/raw/commit/%s/%s", repo.Host, repo.Path(), commit, path)
}
