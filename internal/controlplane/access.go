package controlplane

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
)

// requestKey holds the HTTP request of an API call, whose address the audit log
// keeps when the call is refused.
type requestKey struct{}

// newAccess is the checker every path that makes Jidoka act asks. It reads the
// forges and the config through the server, which a reload changes.
func newAccess(people *identity.Store, server func() *Server) *access.Checker {
	return &access.Checker{
		People: team{people},
		Forges: func() forge.Forges { return server().state().forges },
		Apps: func(host string) []string {
			issues := server().state().config.GitHubIssues
			if host != forge.GitHubHost || !issues.Enabled() {
				return nil
			}
			return slices.Clone(issues.AllowedApps)
		},
		Refused: func(ctx context.Context, refusal *access.Refusal) { server().auditRefusal(ctx, refusal) },
		Unread: func(repo string, err error) {
			fmt.Fprintf(server().log, "jidoka: %s is hidden from people who are not admins, because its forge did not say who may read it: %v\n", repo, err)
		},
	}
}

// auditRefusal records a write the forge's permissions did not allow. A person
// who called the API is the actor. Otherwise the actor is the one that Jidoka
// would act for.
func (s *Server) auditRefusal(ctx context.Context, refusal *access.Refusal) {
	id, name := string(refusal.ActsFor), refusal.Who
	if caller, ok := principalFromContext(ctx); ok {
		id, name = caller.TokenID, caller.Name
		if caller.UserID != "" {
			id = caller.UserID
		}
	}
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	s.audit(r, "forge.write.refused", id, name, refusal.Target, "denied",
		slog.String("attempted", refusal.Action), slog.String("repository", refusal.Repo),
		slog.String("reason", refusal.Reason), slog.Bool("transient", refusal.Transient))
}

// actsFor is whom a job acts for when the caller asks for it. That is the user
// signed in, the owner of the token used, or the operator for a token made on
// the host.
func (s *Server) actsFor(ctx context.Context) (jobs.ActsFor, error) {
	caller, ok := principalFromContext(ctx)
	if !ok || caller.maker() == (identity.Maker{}) {
		return "", nil
	}
	user, err := s.identity.ActsFor(ctx, caller.maker())
	if err != nil {
		return "", err
	}
	if user == "" {
		return jobs.ActsForOperator, nil
	}
	return jobs.ActsForUser(user), nil
}

// team is the identity store as access.People.
type team struct{ people *identity.Store }

func (t team) Person(ctx context.Context, id string) (access.Person, error) {
	return person(t.people.UserByID(ctx, id))
}

func (t team) Holder(ctx context.Context, host, accountID string) (access.Person, error) {
	return person(t.people.UserByAccount(ctx, host, accountID))
}

func person(user identity.User, err error) (access.Person, error) {
	if errors.Is(err, identity.ErrNotFound) {
		return access.Person{}, access.ErrNoPerson
	}
	if err != nil {
		return access.Person{}, err
	}
	found := access.Person{
		ID: user.ID, Name: user.GitHubLogin(), Admin: user.Role == identity.UserRoleAdmin,
		MayStartJobs: user.MayStartJobs(), Accounts: map[string]forge.Account{},
	}
	for _, account := range user.Accounts {
		found.Accounts[account.Host] = forge.Account{ID: account.ID, Login: account.Login}
	}
	return found, nil
}
