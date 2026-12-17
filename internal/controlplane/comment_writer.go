package controlplane

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// commentWriter says whom a comment on a pull request of repo counts as. A
// person counts when they could start a job there, as access.Checker says. A bot
// counts when review_bots lists its login. Jidoka's own account never counts,
// and nor does anyone else.
//
// Most comments ask Jidoka for nothing, so only one that gives jobID's job a
// command is refused in the audit log.
func (s *Server) commentWriter(ctx context.Context, repo forge.RepoRef, account forge.Account, jobID string, commands bool) (ship.Writer, error) {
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
	request := access.Request{Repo: repo.String(), Action: "take a comment on a pull request", Target: jobID, Repeats: true, Quiet: !commands}
	actsFor, err := s.access.Sender(ctx, repo.Host, account.ID, false, request)
	if err == nil {
		request.ActsFor = actsFor
		err = s.access.Check(ctx, request)
	}
	if refusal := access.Refused(err); refusal != nil && !refusal.Unanswered() {
		return ship.Writer{}, nil
	}
	if err != nil {
		return ship.Writer{}, err
	}
	id, _ := actsFor.User()
	user, err := s.identity.UserByID(ctx, id)
	if err != nil {
		return ship.Writer{}, err
	}
	return ship.Writer{By: cmp.Or(memberName(user), user.ID), User: user.ID}, nil
}

// memberName is what a job's log calls a team member.
func memberName(user identity.User) string {
	if login := user.GitHubLogin(); login != "" {
		return login
	}
	return user.Name
}
