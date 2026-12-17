package forgejo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// permissionFresh is how long a permission stands. Forgejo cannot say that an
// answer is unchanged.
const permissionFresh = 5 * time.Minute

// team is a team with access to a repository. Units are none, read, write, admin
// or owner for each part of it.
type team struct {
	ID    int64             `json:"id"`
	Name  string            `json:"name"`
	Units map[string]string `json:"units_map"`
}

func writes(mode string) bool { return mode == "write" || mode == "admin" || mode == "owner" }

func (t team) writesCode() bool { return writes(t.Units["repo.code"]) }

// assignable reports whether Forgejo lets issues be assigned to the team's
// members: they may write any part of the repository, or read pull requests.
func (t team) assignable() bool {
	for _, mode := range t.Units {
		if writes(mode) {
			return true
		}
	}
	return t.Units["repo.pulls"] == "read"
}

func (f *Forge) Permission(ctx context.Context, repo forge.RepoRef, account forge.Account) (forge.Permission, error) {
	return f.permissions.Of(ctx, repo, account)
}

func (f *Forge) Reads(ctx context.Context, repo forge.RepoRef, account forge.Account) (bool, error) {
	return f.permissions.Reads(ctx, repo, account)
}

func (r repository) public() bool { return !r.Private && !r.Internal }

func (f *Forge) public(ctx context.Context, repo forge.RepoRef) (bool, error) {
	settings, err := f.client.repository(ctx, repo)
	return err == nil && settings.public(), err
}

// readsPrivate reports whether account may read a private repository: whoever
// may can be assigned its issues or review. It needs no team, so one the bot
// cannot see into hides nothing from a reader.
func (f *Forge) readsPrivate(ctx context.Context, repo forge.RepoRef, account forge.Account) (bool, error) {
	if assignable, err := f.lists(ctx, repoPath(repo)+"/assignees", account); assignable || err != nil {
		return assignable, err
	}
	return f.lists(ctx, repoPath(repo)+"/reviewers", account)
}

func (f *Forge) exists(ctx context.Context, _ forge.RepoRef, id string) (bool, error) {
	_, err := f.AccountByID(ctx, id)
	if errors.Is(err, forge.ErrNoAccount) {
		return false, nil
	}
	return err == nil, err
}

// askPermission works out an account's permission from lists anyone who may
// read the repository can read. Forgejo answers the plain question only to
// the repository's admins, which the bot must not be.
//
// Whoever may write code is among the people issues can be assigned to. So
// are the members of some teams that may not, and those teams are read to
// leave them out.
func (f *Forge) askPermission(ctx context.Context, repo forge.RepoRef, account forge.Account, _ string) (forge.PermissionAnswer, error) {
	assignable, err := f.lists(ctx, repoPath(repo)+"/assignees", account)
	if err != nil {
		return forge.PermissionAnswer{}, err
	}
	if assignable {
		writes, err := f.assignableForCode(ctx, repo, account)
		if err != nil {
			return forge.PermissionAnswer{}, err
		}
		if writes {
			return forge.PermissionAnswer{Permission: forge.PermissionWrite}, nil
		}
	}
	settings, err := f.client.repository(ctx, repo)
	if err != nil {
		return forge.PermissionAnswer{}, err
	}
	reads := assignable || settings.public()
	if !reads {
		// On a private repository, whoever may read it can review.
		if reads, err = f.lists(ctx, repoPath(repo)+"/reviewers", account); err != nil {
			return forge.PermissionAnswer{}, err
		}
	}
	if reads {
		return forge.PermissionAnswer{Permission: forge.PermissionRead}, nil
	}
	return forge.PermissionAnswer{Permission: forge.PermissionNone}, nil
}

// assignableForCode reports whether account, which issues can be assigned to,
// may write code. Someone in a team that explains it without the code counts
// only when Jidoka also sees them in a team that writes code.
func (f *Forge) assignableForCode(ctx context.Context, repo forge.RepoRef, account forge.Account) (bool, error) {
	var teams []team
	err := f.client.do(ctx, http.MethodGet, repoPath(repo)+"/teams", nil, nil, &teams)
	// Only an organization's repository has teams.
	if status(err) == http.StatusMethodNotAllowed {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	explained := false
	for _, each := range teams {
		if each.writesCode() || !each.assignable() {
			continue
		}
		in, err := f.inTeam(ctx, each, account)
		if hidden(err) {
			return false, forge.Classify(forge.Permanent, fmt.Errorf("cannot tell who may write code to %s without seeing who is in the team %s: add %s to that team on %s, and give its token the organization (read) scope", repo.Path(), each.Name, f.options.Handle, f.options.Host))
		}
		if err != nil {
			return false, err
		}
		explained = explained || in
	}
	if !explained {
		return true, nil
	}
	for _, each := range teams {
		if !each.writesCode() {
			continue
		}
		if in, err := f.inTeam(ctx, each, account); in || err != nil && !hidden(err) {
			return in, err
		}
	}
	return false, nil
}

func (f *Forge) inTeam(ctx context.Context, team team, account forge.Account) (bool, error) {
	members, err := list(ctx, f.client, fmt.Sprintf("/teams/%d/members", team.ID), nil, 0, isAccount(account))
	return slices.ContainsFunc(members, isAccount(account)), err
}

// Forgejo sends a list of people whole, so lists reads no pages.
func (f *Forge) lists(ctx context.Context, path string, account forge.Account) (bool, error) {
	var people []user
	err := f.client.do(ctx, http.MethodGet, path, nil, nil, &people)
	return slices.ContainsFunc(people, isAccount(account)), err
}

func isAccount(account forge.Account) func(user) bool {
	return func(u user) bool { return u.id() == account.ID }
}

// hidden reports whether Forgejo will not show the bot a team: it is not in
// the team, or its token lacks the scope.
func hidden(err error) bool {
	return status(err) == http.StatusForbidden || status(err) == http.StatusNotFound
}

// status is the HTTP status Forgejo failed a request with, or 0.
func status(err error) int {
	var failure *apiError
	if errors.As(err, &failure) {
		return failure.Status
	}
	return 0
}
