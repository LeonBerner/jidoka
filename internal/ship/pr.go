package ship

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// When the job already has an open pull request, OpenPR rewrites its title,
// body and base instead, so it never opens a second one. recorded is the
// number of the pull request that the job recorded, or 0. A pull request it
// opens is assigned to starter once, who can take it off again for good.
func OpenPR(ctx context.Context, host forge.Step, repo forge.RepoRef, change forge.PRChange, recorded int, starter Starter, log io.Writer) (string, error) {
	if change.Head == "" {
		return "", errors.New("no branch to open a pull request for")
	}
	if change.Title == "" {
		return "", errors.New("a pull request needs a title")
	}
	existing, err := jobPR(ctx, host, repo, change.Head, change.Base, recorded)
	if err != nil {
		return "", err
	}
	if existing == nil || existing.State != forge.PROpen {
		url, err := host.CreatePR(ctx, repo, change)
		if err == nil && starter.Known() {
			if err := assign(ctx, host, repo, change, starter.Login); err != nil {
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

func assign(ctx context.Context, host forge.Step, repo forge.RepoRef, change forge.PRChange, login string) error {
	opened, err := host.BranchPR(ctx, repo, change.Head, change.Base)
	if err != nil {
		return err
	}
	if opened == nil {
		return errors.New("the forge does not show it yet")
	}
	return host.Assign(ctx, repo, opened.Number, login)
}

// jobPR finds the pull request of a job, which merges branch into base. A
// branch can have pull requests into more than one base, and only the one into
// the job's base is the job's. An empty base is the default branch.
//
// A person can change the base of a pull request on the forge. So the pull
// request that the job recorded by its number stays the job's, whatever its
// base is now. Its head must still be the job's branch. Each run of a job uses
// the same branch. So an open pull request into the job's base comes before a
// recorded one that is not open.
func jobPR(ctx context.Context, host forge.Step, repo forge.RepoRef, branch, base string, recorded int) (*forge.BranchPR, error) {
	var known *forge.BranchPR
	if recorded > 0 {
		pr, err := host.PRByNumber(ctx, repo, recorded)
		if err != nil {
			return nil, err
		}
		if pr != nil && pr.Head == branch {
			known = pr
		}
		if known != nil && known.State == forge.PROpen {
			return known, nil
		}
	}
	found, err := host.BranchPR(ctx, repo, branch, base)
	if err != nil {
		return nil, err
	}
	if known != nil && (found == nil || found.State != forge.PROpen) {
		return known, nil
	}
	return found, nil
}
