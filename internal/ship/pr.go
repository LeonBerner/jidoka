package ship

import (
	"context"
	"errors"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// OpenPR opens the pull request for change.Head and returns its URL. When the
// branch already has an open pull request, OpenPR rewrites its title, body and
// base instead, so running it again never opens a second one. A refusal reads
// as the forge's own answer.
func OpenPR(ctx context.Context, host forge.Step, repo forge.RepoRef, change forge.PRChange) (string, error) {
	if change.Head == "" {
		return "", errors.New("no branch to open a pull request for")
	}
	if change.Title == "" {
		return "", errors.New("a pull request needs a title")
	}
	existing, err := host.BranchPR(ctx, repo, change.Head)
	if err != nil {
		return "", err
	}
	if existing == nil || existing.State != forge.PROpen {
		return host.CreatePR(ctx, repo, change)
	}
	if err := host.EditPR(ctx, repo, existing.Number, change); err != nil {
		return "", err
	}
	if existing.URL != "" {
		return existing.URL, nil
	}
	return host.PRURL(repo, existing.Number), nil
}
