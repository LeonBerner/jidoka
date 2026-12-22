package forgetest

import (
	"context"
	"fmt"
	"slices"

	"github.com/LeonBerner/jidoka/internal/forge"
)

type Step struct {
	PR *forge.BranchPR
	// Base is the base of PR. Empty is the default branch.
	Base string
	// Others are more pull requests of the repository, which only PRByNumber
	// reads.
	Others     []*forge.BranchPR
	Err        error
	CreateErr  error
	AssignErr  error
	Created    []forge.PRChange
	Edited     []forge.PRChange
	Cloned     []string
	Calls      []string
	NextNumber int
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

func (s *Step) BranchPR(_ context.Context, _ forge.RepoRef, branch, base string) (*forge.BranchPR, error) {
	call := "find " + branch
	if base != "" {
		call += " into " + base
	}
	if err := s.record("%s", call); err != nil {
		return nil, err
	}
	// A test that gives PR no head asks about its branch.
	if s.PR == nil || s.Base != base || s.PR.Head != "" && s.PR.Head != branch {
		return nil, nil
	}
	return copyPR(s.PR), nil
}

func (s *Step) PRByNumber(_ context.Context, _ forge.RepoRef, number int) (*forge.BranchPR, error) {
	if err := s.record("read %d", number); err != nil {
		return nil, err
	}
	for _, pr := range append([]*forge.BranchPR{s.PR}, s.Others...) {
		if pr != nil && pr.Number == number {
			return copyPR(pr), nil
		}
	}
	return nil, nil
}

func copyPR(pr *forge.BranchPR) *forge.BranchPR {
	found := *pr
	found.Comments = slices.Clone(pr.Comments)
	found.Labels = slices.Clone(pr.Labels)
	return &found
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
	s.PR, s.Base = &forge.BranchPR{Number: number, Head: change.Head, URL: s.PRURL(repo, number), State: forge.PROpen}, change.Base
	return s.PR.URL, nil
}

func (s *Step) EditPR(_ context.Context, _ forge.RepoRef, number int, change forge.PRChange) error {
	if err := s.record("edit %d", number); err != nil {
		return err
	}
	s.Edited = append(s.Edited, change)
	if change.Base != "" && s.PR != nil && s.PR.Number == number {
		s.Base = change.Base
	}
	return nil
}

func (s *Step) Comment(_ context.Context, _ forge.RepoRef, number int, body string) error {
	if err := s.record("comment %d", number); err != nil {
		return err
	}
	if s.PR != nil && s.PR.Number == number {
		s.PR.Comments = append(s.PR.Comments, forge.PRComment{Body: forge.Mark(body)})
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

func (s *Step) Assign(_ context.Context, _ forge.RepoRef, number int, login string) error {
	if err := s.record("assign %d %s", number, login); err != nil {
		return err
	}
	return s.AssignErr
}

func (s *Step) PRURL(repo forge.RepoRef, number int) string {
	return fmt.Sprintf("https://%s/%s/pull/%d", repo.Host, repo.Path(), number)
}

func (s *Step) RawURL(repo forge.RepoRef, commit, path string) string {
	return fmt.Sprintf("https://%s/%s/raw/%s/%s", repo.Host, repo.Path(), commit, path)
}
