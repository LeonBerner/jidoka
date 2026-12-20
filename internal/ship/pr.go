package ship

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// When the branch already has an open pull request, OpenPR rewrites its title,
// body and base instead. So OpenPR never opens a second one when it runs again. A
// refusal reads as the forge's own answer. A pull request it opens is assigned to
// starter, who can take it off again for good. One that cannot be is open all the
// same, and log says why.
func OpenPR(ctx context.Context, host forge.Step, repo forge.RepoRef, change forge.PRChange, starter Starter, log io.Writer) (string, error) {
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
		url, err := host.CreatePR(ctx, repo, change)
		if err == nil && starter.Known() {
			if err := assign(ctx, host, repo, change.Head, starter.Login); err != nil {
				fmt.Fprintf(log, "jidoka: the pull request is not assigned to %s: %v\n", starter.Login, err)
			}
		}
		return url, err
	}
	if err := host.EditPR(ctx, repo, existing.Number, change); err != nil {
		return "", err
	}
	if existing.URL != "" {
		return existing.URL, nil
	}
	return host.PRURL(repo, existing.Number), nil
}

func assign(ctx context.Context, host forge.Step, repo forge.RepoRef, branch, login string) error {
	opened, err := host.BranchPR(ctx, repo, branch)
	if err != nil {
		return err
	}
	if opened == nil {
		return errors.New("the forge does not show it yet")
	}
	return host.Assign(ctx, repo, opened.Number, login)
}
