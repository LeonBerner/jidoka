package github

import (
	"context"
	"errors"
	"fmt"

	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/forge/github/internal/ghclient"
)

type Step struct {
	client *ghclient.Client
}

var _ forge.Step = (*Step)(nil)

func NewStep(token string) *Step {
	client := ghclient.New().WithToken(func(context.Context, string) (string, error) { return token, nil }).InStep()
	return &Step{client: client}
}

func (s *Step) Clone(ctx context.Context, repo forge.RepoRef, directory string) error {
	return stepFailure(s.client.Clone(ctx, repo.Path(), directory))
}

// BranchPR finds the pull request as Forge.FindPR does. A step and the
// control plane therefore never take two pull requests for the one of a job.
func (s *Step) BranchPR(ctx context.Context, repo forge.RepoRef, branch, base string) (*forge.BranchPR, error) {
	found, err := s.client.FindPR(ctx, repo.Path(), branch, base)
	if err != nil || found == nil {
		return nil, stepFailure(err)
	}
	return s.PRByNumber(ctx, repo, found.Number)
}

func (s *Step) PRByNumber(ctx context.Context, repo forge.RepoRef, number int) (*forge.BranchPR, error) {
	found, err := s.client.BranchPR(ctx, repo.Path(), number)
	if err != nil || found == nil {
		return nil, stepFailure(err)
	}
	pr := &forge.BranchPR{Number: found.Number, URL: found.URL, State: prState(found.State), HeadSHA: found.HeadRefOid}
	if !found.IsCrossRepository {
		pr.Head = found.HeadRefName
	}
	for _, comment := range found.Comments {
		pr.Comments = append(pr.Comments, forge.PRComment{Body: comment.Body, Hidden: comment.IsMinimized})
	}
	for _, label := range found.Labels {
		pr.Labels = append(pr.Labels, label.Name)
	}
	return pr, nil
}

func (s *Step) CreatePR(ctx context.Context, repo forge.RepoRef, change forge.PRChange) (string, error) {
	url, err := s.client.CreatePR(ctx, repo.Path(), change.Head, change.Base, change.Title, change.Body)
	return url, stepFailure(err)
}

func (s *Step) EditPR(ctx context.Context, repo forge.RepoRef, number int, change forge.PRChange) error {
	return stepFailure(s.client.EditPR(ctx, repo.Path(), number, change.Base, change.Title, change.Body))
}

func (s *Step) Comment(ctx context.Context, repo forge.RepoRef, number int, body string) error {
	return stepFailure(s.client.PostComment(ctx, repo.Path(), number, forge.Mark(body)))
}

func (s *Step) EnsureLabel(ctx context.Context, repo forge.RepoRef, label forge.Label) error {
	return stepFailure(s.client.CreateLabel(ctx, repo.Path(), label.Name, label.Color, label.Description))
}

func (s *Step) AddLabel(ctx context.Context, repo forge.RepoRef, number int, label string) error {
	return stepFailure(s.client.AddLabel(ctx, repo.Path(), number, label))
}

func (s *Step) RemoveLabel(ctx context.Context, repo forge.RepoRef, number int, label string) error {
	return stepFailure(s.client.RemoveLabel(ctx, repo.Path(), number, label))
}

func (s *Step) Assign(ctx context.Context, repo forge.RepoRef, number int, login string) error {
	assigned, err := s.client.Assign(ctx, repo.Path(), number, login)
	if err != nil {
		return stepFailure(err)
	}
	if !assigned {
		return forge.Classify(forge.Permanent, fmt.Errorf("GitHub does not let %s be assigned in %s", login, repo))
	}
	return nil
}

func (s *Step) PRURL(repo forge.RepoRef, number int) string { return prURL(repo, number) }

func (s *Step) RawURL(repo forge.RepoRef, commit, path string) string {
	return fmt.Sprintf("https://github.com/%s/raw/%s/%s", repo.Path(), commit, path)
}

// stepFailure reads as GitHub's own answer, so a step's log says what GitHub
// refused and not how gh was called.
func stepFailure(err error) error {
	classified := classify(err)
	var failure *ghclient.Error
	if classified == nil || !errors.As(err, &failure) || failure.Detail == "" {
		return classified
	}
	message := errors.New(failure.Detail)
	if kind := forge.KindOf(classified); kind != "" {
		return forge.Classify(kind, message)
	}
	return message
}
