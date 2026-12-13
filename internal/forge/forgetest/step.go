package forgetest

import (
	"context"
	"fmt"
	"slices"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// Step is an in-memory forge as a step sees it, with one branch's pull
// request. Calls records each call in a short form, such as "comment 7" or
// "add-label 7 merge-gate:observe".
type Step struct {
	// PR is the branch's pull request, or nil when it has none.
	PR *forge.BranchPR
	// Err, when set, fails every call.
	Err error
	// CreateErr fails CreatePR, such as the forge refusing it.
	CreateErr error
	// Created and Edited are the changes CreatePR and EditPR were given.
	Created []forge.PRChange
	Edited  []forge.PRChange
	// Cloned lists the directories Clone was asked to fill.
	Cloned []string
	Calls  []string
	// NextNumber numbers the next pull request CreatePR opens.
	NextNumber int
	// Default is the repository's default branch, or main when empty.
	Default string
}

var _ forge.Step = (*Step)(nil)

func (s *Step) record(format string, args ...any) error {
	s.Calls = append(s.Calls, fmt.Sprintf(format, args...))
	return s.Err
}

func (s *Step) Clone(_ context.Context, repo forge.RepoRef, directory string) error {
	if err := s.record("clone %s", repo); err != nil {
		return err
	}
	s.Cloned = append(s.Cloned, directory)
	return nil
}

func (s *Step) BranchPR(_ context.Context, _ forge.RepoRef, branch string) (*forge.BranchPR, error) {
	if err := s.record("find %s", branch); err != nil {
		return nil, err
	}
	if s.PR == nil {
		return nil, nil
	}
	found := *s.PR
	found.Comments = slices.Clone(s.PR.Comments)
	found.Labels = slices.Clone(s.PR.Labels)
	return &found, nil
}

func (s *Step) DefaultBranch(_ context.Context, _ forge.RepoRef) (string, error) {
	if err := s.record("default-branch"); err != nil {
		return "", err
	}
	if s.Default == "" {
		return "main", nil
	}
	return s.Default, nil
}

func (s *Step) CreatePR(_ context.Context, repo forge.RepoRef, change forge.PRChange) (string, error) {
	if err := s.record("create %s", change.Head); err != nil {
		return "", err
	}
	if s.CreateErr != nil {
		return "", s.CreateErr
	}
	if s.NextNumber == 0 {
		s.NextNumber = 1
	}
	number := s.NextNumber
	s.NextNumber++
	s.Created = append(s.Created, change)
	s.PR = &forge.BranchPR{Number: number, URL: s.PRURL(repo, number), State: forge.PROpen}
	return s.PR.URL, nil
}

func (s *Step) EditPR(_ context.Context, _ forge.RepoRef, number int, change forge.PRChange) error {
	if err := s.record("edit %d", number); err != nil {
		return err
	}
	s.Edited = append(s.Edited, change)
	return nil
}

func (s *Step) Comment(_ context.Context, _ forge.RepoRef, number int, body string) error {
	if err := s.record("comment %d", number); err != nil {
		return err
	}
	if s.PR != nil && s.PR.Number == number {
		s.PR.Comments = append(s.PR.Comments, forge.PRComment{Body: body})
	}
	return nil
}

func (s *Step) EnsureLabel(_ context.Context, _ forge.RepoRef, label forge.Label) error {
	return s.record("ensure-label %s %s", label.Name, label.Color)
}

func (s *Step) AddLabel(_ context.Context, _ forge.RepoRef, number int, label string) error {
	if err := s.record("add-label %d %s", number, label); err != nil {
		return err
	}
	if s.PR != nil && s.PR.Number == number && !slices.Contains(s.PR.Labels, label) {
		s.PR.Labels = append(s.PR.Labels, label)
	}
	return nil
}

func (s *Step) RemoveLabel(_ context.Context, _ forge.RepoRef, number int, label string) error {
	if err := s.record("remove-label %d %s", number, label); err != nil {
		return err
	}
	if s.PR != nil && s.PR.Number == number {
		s.PR.Labels = slices.DeleteFunc(s.PR.Labels, func(name string) bool { return name == label })
	}
	return nil
}

func (s *Step) PRURL(repo forge.RepoRef, number int) string {
	return fmt.Sprintf("https://%s/%s/pull/%d", repo.Host, repo.Path(), number)
}

func (s *Step) RawURL(repo forge.RepoRef, commit, path string) string {
	return fmt.Sprintf("https://%s/%s/raw/%s/%s", repo.Host, repo.Path(), commit, path)
}
