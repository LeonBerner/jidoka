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

type commentWriters struct {
	current *current
	people  *identity.Store
	access  *access.Checker
}

func (w commentWriters) writer(ctx context.Context, repo forge.RepoRef, account forge.Account, jobID string, commands bool) (ship.Writer, error) {
	st := w.current.state.Load()
	handle, bots := st.config.CommentAccounts(repo.Host)
	if account.Login == "" || strings.EqualFold(account.Login, handle) {
		return ship.Writer{}, nil
	}
	host, err := st.live.Forges.For(repo)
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
	if account.Bot || account.ID == "" || w.people == nil {
		return ship.Writer{}, nil
	}
	request := access.Request{Repo: repo.String(), Action: "take a comment on a pull request", Target: jobID, Repeats: true, Quiet: !commands}
	actsFor, err := w.access.Sender(ctx, repo.Host, account.ID, false, request)
	if err == nil {
		request.ActsFor = actsFor
		err = w.access.Check(ctx, request)
	}
	// A check with no answer stays an error, because a zero Writer lets the pull request merge past the comment.
	if refusal := access.Refused(err); refusal != nil && !refusal.Unanswered() {
		return ship.Writer{}, nil
	}
	if err != nil {
		return ship.Writer{}, err
	}
	id, _ := actsFor.User()
	user, err := w.people.UserByID(ctx, id)
	if err != nil {
		return ship.Writer{}, err
	}
	return ship.Writer{By: cmp.Or(memberName(user), user.ID), User: user.ID}, nil
}

func memberName(user identity.User) string {
	if login := user.GitHubLogin(); login != "" {
		return login
	}
	return user.Name
}
