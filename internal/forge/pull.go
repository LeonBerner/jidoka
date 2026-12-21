package forge

import "context"

type Pull interface {
	Name() string
	Read(ctx context.Context) (PullRequest, error)
	Checks(ctx context.Context) ([]Check, error)
	CheckOutput(ctx context.Context, check Check) (CheckOutput, error)
	RerunCheck(ctx context.Context, check Check) error
	RequiredChecks(ctx context.Context) ([]RequiredCheck, error)
	UnmetRules(ctx context.Context, starter Account) ([]string, error)
	// A host can merge a pull request and lose the answer. So Merge reads the
	// pull request again after an error that can pass. A pull request merged at
	// head returns its merge commit and no error. One in the merge queue at
	// head returns Queued. Any other read returns the first error, so read
	// before you merge again.
	Merge(ctx context.Context, head string) (MergeResult, error)
	DeleteBranch(ctx context.Context) error
	UpdateBranch(ctx context.Context) error
	Diff(ctx context.Context) (string, error)
	Parents(ctx context.Context, sha string) ([]string, error)
	OnBase(ctx context.Context, sha string) (bool, error)
}

func PullOn(f Forge, repo RepoRef, number int) Pull {
	return boundPull{forge: f, repo: repo, number: number}
}

type boundPull struct {
	forge  Forge
	repo   RepoRef
	number int
}

func (p boundPull) Name() string { return p.repo.ForgeName() }

func (p boundPull) Read(ctx context.Context) (PullRequest, error) {
	return p.forge.PullRequest(ctx, p.repo, p.number)
}

func (p boundPull) Checks(ctx context.Context) ([]Check, error) {
	return p.forge.Checks(ctx, p.repo, p.number)
}

func (p boundPull) CheckOutput(ctx context.Context, check Check) (CheckOutput, error) {
	return p.forge.CheckOutput(ctx, p.repo, p.number, check)
}

func (p boundPull) RerunCheck(ctx context.Context, check Check) error {
	return p.forge.RerunCheck(ctx, p.repo, p.number, check)
}

func (p boundPull) RequiredChecks(ctx context.Context) ([]RequiredCheck, error) {
	return p.forge.RequiredChecks(ctx, p.repo, p.number)
}

func (p boundPull) UnmetRules(ctx context.Context, starter Account) ([]string, error) {
	return p.forge.UnmetRules(ctx, p.repo, p.number, starter)
}

func (p boundPull) Merge(ctx context.Context, head string) (MergeResult, error) {
	merged, err := p.forge.Merge(ctx, p.repo, p.number, head)
	if err == nil || !IsTransient(err) || head == "" {
		return merged, err
	}
	found, readErr := p.Read(ctx)
	switch {
	case readErr != nil || found.HeadSHA != head:
		return MergeResult{}, err
	case found.State == PRMerged:
		return MergeResult{MergeSHA: found.MergeSHA}, nil
	case found.State == PROpen && found.Queued:
		return MergeResult{Queued: true}, nil
	}
	return MergeResult{}, err
}

func (p boundPull) DeleteBranch(ctx context.Context) error {
	return p.forge.DeleteBranch(ctx, p.repo, p.number)
}

func (p boundPull) UpdateBranch(ctx context.Context) error {
	return p.forge.UpdateBranch(ctx, p.repo, p.number)
}

func (p boundPull) Diff(ctx context.Context) (string, error) {
	return p.forge.PullDiff(ctx, p.repo, p.number)
}

func (p boundPull) Parents(ctx context.Context, sha string) ([]string, error) {
	return p.forge.Parents(ctx, p.repo, sha)
}

func (p boundPull) OnBase(ctx context.Context, sha string) (bool, error) {
	return p.forge.OnBase(ctx, p.repo, p.number, sha)
}
