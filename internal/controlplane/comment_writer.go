package controlplane

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// commentWriter says whom a comment on a pull request of repo counts as. A
// person counts when their account is linked to a team member who may start
// jobs and the forge says the account may write to repo. A bot counts when
// review_bots lists its login. Jidoka's own account never counts, and nor does
// anyone else.
//
// The team is asked first, so a stranger's comment costs no call to the forge.
func (s *Server) commentWriter(ctx context.Context, repo forge.RepoRef, account forge.Account) (ship.Writer, error) {
	st := s.state()
	handle, bots := st.config.CommentAccounts(repo.Host)
	if account.Login == "" || strings.EqualFold(account.Login, handle) {
		return ship.Writer{}, nil
	}
	host, err := st.forges.For(repo)
	if err != nil {
		return ship.Writer{}, err
	}
	if slices.ContainsFunc(bots, func(login string) bool { return strings.EqualFold(login, account.Login) }) {
		// With a GitHub App, runs comment as the app's bot and not as the handle.
		own, err := host.Identity(ctx)
		if err != nil && !errors.Is(err, forge.ErrNoIdentity) {
			return ship.Writer{}, err
		}
		if strings.EqualFold(own.Name, account.Login) {
			return ship.Writer{}, nil
		}
		return ship.Writer{By: account.Login, Bot: true}, nil
	}
	if account.Bot || account.ID == "" || s.identity == nil {
		return ship.Writer{}, nil
	}
	user, err := s.identity.UserByAccount(ctx, repo.Host, account.ID)
	if errors.Is(err, identity.ErrNotFound) {
		return ship.Writer{}, nil
	}
	if err != nil {
		return ship.Writer{}, err
	}
	if may, err := s.identity.MayStartJobs(ctx, user.ID); err != nil || !may {
		return ship.Writer{}, err
	}
	if may, err := host.Permission(ctx, repo, account); err != nil || may != forge.PermissionWrite {
		return ship.Writer{}, err
	}
	return ship.Writer{By: cmp.Or(memberName(user), user.ID)}, nil
}

// memberName is what a job's log calls a team member.
func memberName(user identity.User) string {
	if login := user.GitHubLogin(); login != "" {
		return login
	}
	return user.Name
}
