package identity

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/identity/internal/sqlitedb"
)

const GitHubHost = "github.com"

var (
	ErrAccountTaken  = errors.New("another member is linked to that account")
	ErrSignInAccount = errors.New("the github.com account is the one a person signs in with")
)

// ID never changes. Login is only the name the account had when last seen.
type ForgeAccount struct {
	Host  string `json:"host"`
	ID    string `json:"id"`
	Login string `json:"login"`
}

func (u User) Account(host string) (ForgeAccount, bool) {
	for _, account := range u.Accounts {
		if account.Host == host {
			return account, true
		}
	}
	return ForgeAccount{}, false
}

func (u User) GitHubLogin() string {
	account, _ := u.Account(GitHubHost)
	return account.Login
}

func (s *Store) ForgeAccounts(ctx context.Context, userID string) ([]ForgeAccount, error) {
	return accountsOf(ctx, s.pool, userID)
}

func (s *Store) LinkForgeAccount(ctx context.Context, userID string, account ForgeAccount) (User, error) {
	if account.Host == GitHubHost {
		return User{}, ErrSignInAccount
	}
	if strings.TrimSpace(account.Host) == "" || account.ID == "" || account.Login == "" {
		return User{}, errors.New("an account needs its host, ID and login")
	}
	var linked User
	err := s.inTx(ctx, func(tx transaction) error {
		if err := tx.LockAuthState(ctx); err != nil {
			return err
		}
		row, err := tx.GetUser(ctx, userID)
		if err != nil {
			return found(err)
		}
		holder, err := tx.GetAccountHolder(ctx, sqlitedb.GetAccountHolderParams{Host: account.Host, AccountID: account.ID})
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		case holder != userID:
			return ErrAccountTaken
		}
		if err := putAccount(ctx, tx, userID, account); err != nil {
			return err
		}
		linked, err = withAccounts(ctx, tx, userFrom(row))
		return err
	})
	return linked, err
}

func (s *Store) UnlinkForgeAccount(ctx context.Context, userID, host string) (User, error) {
	if host == GitHubHost {
		return User{}, ErrSignInAccount
	}
	var unlinked User
	err := s.inTx(ctx, func(tx transaction) error {
		row, err := tx.GetUser(ctx, userID)
		if err != nil {
			return found(err)
		}
		removed, err := tx.DeleteForgeAccount(ctx, sqlitedb.DeleteForgeAccountParams{UserID: userID, Host: host})
		if err != nil {
			return err
		}
		if removed == 0 {
			return ErrNotFound
		}
		unlinked, err = withAccounts(ctx, tx, userFrom(row))
		return err
	})
	return unlinked, err
}

func putAccount(ctx context.Context, tx transaction, userID string, account ForgeAccount) error {
	return tx.PutForgeAccount(ctx, sqlitedb.PutForgeAccountParams{UserID: userID, Host: account.Host, AccountID: account.ID, Login: account.Login})
}

func withAccounts(ctx context.Context, q queries, user User) (User, error) {
	accounts, err := accountsOf(ctx, q, user.ID)
	user.Accounts = accounts
	return user, err
}

func accountsOf(ctx context.Context, q queries, userID string) ([]ForgeAccount, error) {
	rows, err := q.ListForgeAccountsOfUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	accounts := make([]ForgeAccount, len(rows))
	for i, row := range rows {
		accounts[i] = accountFrom(row)
	}
	return sortAccounts(accounts), nil
}

func accountFrom(row sqlitedb.ForgeAccount) ForgeAccount {
	return ForgeAccount{Host: row.Host, ID: row.AccountID, Login: row.Login}
}

// Sorting here, not in SQL, keeps the order the same whatever the collation of
// an engine.
func sortAccounts(accounts []ForgeAccount) []ForgeAccount {
	slices.SortFunc(accounts, func(a, b ForgeAccount) int {
		if (a.Host == GitHubHost) != (b.Host == GitHubHost) {
			if a.Host == GitHubHost {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Host, b.Host)
	})
	return accounts
}
