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

// GitHubHost is github.com, where people sign in.
const GitHubHost = "github.com"

var (
	// ErrAccountTaken means another person is linked to that account.
	ErrAccountTaken = errors.New("another member is linked to that account")
	// ErrSignInAccount means a link or unlink named github.com, whose account
	// only signing in sets.
	ErrSignInAccount = errors.New("the github.com account is the one a person signs in with")
)

// ForgeAccount is a person's account on one forge. ID is the forge's numeric
// ID, which never changes; Login only caches the name it had when last seen.
type ForgeAccount struct {
	Host  string `json:"host"`
	ID    string `json:"id"`
	Login string `json:"login"`
}

// Account is the person's account on host.
func (u User) Account(host string) (ForgeAccount, bool) {
	for _, account := range u.Accounts {
		if account.Host == host {
			return account, true
		}
	}
	return ForgeAccount{}, false
}

// GitHubLogin is the login of the person's github.com account, which they sign
// in with.
func (u User) GitHubLogin() string {
	account, _ := u.Account(GitHubHost)
	return account.Login
}

// ForgeAccounts lists a person's accounts, github.com first, then by host.
func (s *Store) ForgeAccounts(ctx context.Context, userID string) ([]ForgeAccount, error) {
	return accountsOf(ctx, s.pool, userID)
}

// LinkForgeAccount links a person to their account on account.Host, in place of
// any account they had there. It returns ErrNotFound for no such person,
// ErrAccountTaken when another person has the account, and ErrSignInAccount
// for github.com.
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

// UnlinkForgeAccount removes a person's account on host. It returns ErrNotFound
// when they have none there, and ErrSignInAccount for github.com.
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

// withAccounts is user with their accounts read on q.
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

// sortAccounts puts github.com first, then the others by host. Sorting here,
// not in SQL, keeps the order the same whatever an engine's collation.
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
