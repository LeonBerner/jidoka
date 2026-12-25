package controlplane

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
)

func newAccess(people *identity.Store, now *current, audit *apicall.AuditLog, log io.Writer) *access.Checker {
	return &access.Checker{
		People: team{people},
		Forges: func() forge.Forges { return now.Settings().Forges },
		Apps: func(host string) []string {
			issues := now.state.Load().config.GitHubIssues
			if host != forge.GitHubHost || !issues.Enabled() {
				return nil
			}
			return slices.Clone(issues.AllowedApps)
		},
		Refused: audit.WriteRefused,
		Unread: func(repo string, err error) {
			fmt.Fprintf(log, "jidoka: %s is hidden from people who are not admins, because its forge did not say who may read it: %v\n", repo, err)
		},
	}
}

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
