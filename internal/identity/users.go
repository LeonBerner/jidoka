package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/identity/internal/sqlitedb"
)

const (
	UserRoleAdmin  = "admin"
	UserRoleMember = "member"
	UserRoleViewer = "viewer"
)

// ErrLastAdmin is returned when a role change or disable would leave zero active admins.
var ErrLastAdmin = errors.New("cannot demote or disable the last active admin")

// RoleToScope maps a human user role to Jidoka's operator scope. A role it does
// not know gets ScopeNone, which allows nothing.
func RoleToScope(role string) string {
	switch role {
	case UserRoleAdmin:
		return ScopeAll
	case UserRoleMember:
		return ScopeRun
	case UserRoleViewer:
		return ScopeRead
	default:
		return ScopeNone
	}
}

// mayHold reports whether a person with role may own a token with tokenRole
// and scope. Only admins make tokens, so an admin may own any; anyone else
// only an operator token that can do no more than their role allows.
func mayHold(role, tokenRole, scope string) bool {
	if role == UserRoleAdmin {
		return true
	}
	return tokenRole == RoleOperator && AllowsScope(RoleOperator, RoleToScope(role), scope)
}

// ScopeToUserRole maps an operator token scope to the equivalent RBAC role.
func ScopeToUserRole(scope string) string {
	switch scope {
	case ScopeAll:
		return UserRoleAdmin
	case ScopeRun:
		return UserRoleMember
	case ScopeRead:
		return UserRoleViewer
	default:
		return UserRoleViewer
	}
}

// ValidUserRole reports whether role is one of admin, member, or viewer.
func ValidUserRole(role string) bool {
	return role == UserRoleAdmin || role == UserRoleMember || role == UserRoleViewer
}

// User is a human team member authenticated via GitHub OAuth.
type User struct {
	ID   string `json:"id"`
	Role string `json:"role"`
	// Accounts are the person's forge accounts, github.com first, then by
	// host. Everyone has a github.com account, which they sign in with.
	Accounts   []ForgeAccount `json:"accounts"`
	Email      string         `json:"email"`
	Name       string         `json:"name"`
	AvatarURL  string         `json:"avatar_url"`
	InvitedBy  string         `json:"invited_by,omitempty"`
	DisabledAt *time.Time     `json:"disabled_at"`
	LastSeenAt *time.Time     `json:"last_seen_at,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at,omitempty"`
}

// MayStartJobs reports whether the team member with that ID may start jobs
// now: they exist, are not disabled, and have a role that allows it.
func (s *Store) MayStartJobs(ctx context.Context, id string) (bool, error) {
	row, err := s.pool.GetUser(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return userFrom(row).MayStartJobs(), nil
}

// MayStartJobs reports whether the person is not disabled and has a role that
// may start jobs.
func (u User) MayStartJobs() bool {
	return u.DisabledAt == nil && AllowsScope(RoleOperator, RoleToScope(u.Role), ScopeRun)
}

// userFrom reads a user's row, without their accounts.
func userFrom(row sqlitedb.User) User {
	return User{
		ID:         row.ID,
		Role:       row.Role,
		Email:      row.Email,
		Name:       row.Name,
		AvatarURL:  row.AvatarUrl,
		InvitedBy:  row.InvitedBy,
		DisabledAt: database.ParseTime(row.DisabledAt),
		CreatedAt:  parseStamp(row.CreatedAt),
		UpdatedAt:  parseStamp(row.UpdatedAt),
	}
}

// ListUsers returns all team members ordered active first, then oldest first,
// along with each member's accounts and most recent session activity timestamp.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.pool.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	linked, err := s.pool.ListForgeAccounts(ctx)
	if err != nil {
		return nil, err
	}
	accounts := map[string][]ForgeAccount{}
	for _, row := range linked {
		accounts[row.UserID] = append(accounts[row.UserID], accountFrom(row))
	}
	users := make([]User, 0, len(rows))
	for _, row := range rows {
		user := userFrom(row.User)
		user.Accounts = sortAccounts(accounts[user.ID])
		user.LastSeenAt = database.ParseTime(sql.NullString{String: row.LastSeenAt, Valid: row.LastSeenAt != ""})
		users = append(users, user)
	}
	return users, nil
}

// FindUserByIDOrLogin looks up a user by exact ID or case-insensitive GitHub handle.
func (s *Store) FindUserByIDOrLogin(ctx context.Context, idOrLogin string) (User, error) {
	key := strings.TrimPrefix(strings.TrimSpace(idOrLogin), "@")
	if key == "" {
		return User{}, ErrNotFound
	}
	row, err := s.pool.GetUserByIDOrLogin(ctx, sqlitedb.GetUserByIDOrLoginParams{Key: key, Host: GitHubHost})
	if err != nil {
		return User{}, found(err)
	}
	return withAccounts(ctx, s.pool, userFrom(row))
}

// ErrSeveralUsers means more than one active member has the email asked for,
// so it names nobody.
var ErrSeveralUsers = errors.New("more than one member has this email")

// UserByAccount returns the member whose account on the forge at host has that
// ID. It returns ErrNotFound when no one is linked to it.
func (s *Store) UserByAccount(ctx context.Context, host, id string) (User, error) {
	holder, err := s.pool.GetAccountHolder(ctx, sqlitedb.GetAccountHolderParams{Host: host, AccountID: id})
	if err != nil {
		return User{}, found(err)
	}
	return s.UserByID(ctx, holder)
}

// UserByID returns the member with that ID in Jidoka.
func (s *Store) UserByID(ctx context.Context, id string) (User, error) {
	row, err := s.pool.GetUser(ctx, id)
	if err != nil {
		return User{}, found(err)
	}
	return withAccounts(ctx, s.pool, userFrom(row))
}

// UserByEmail returns the active member whose email is address, as GitHub
// verified it when they last signed in with GitHub, or, when no active member
// holds it, one who is turned off, so the caller can say so. Two active
// members can hold one address, since GitHub lets an address move between
// accounts; then it is ErrSeveralUsers.
func (s *Store) UserByEmail(ctx context.Context, address string) (User, error) {
	address = lowerEmail(address)
	if address == "" {
		return User{}, ErrNotFound
	}
	rows, err := s.pool.ListUsersByEmail(ctx, address)
	if err != nil {
		return User{}, err
	}
	switch {
	case len(rows) == 0:
		return User{}, ErrNotFound
	case len(rows) > 1 && !rows[1].DisabledAt.Valid:
		return User{}, ErrSeveralUsers
	}
	return withAccounts(ctx, s.pool, userFrom(rows[0]))
}

// lowerEmail is address without the spaces around it and with its ASCII
// letters in lower case. Every email is stored this way, so the queries
// compare emails exactly. It leaves other letters as they are: strings.ToLower
// turns İ (U+0130) into i and the Kelvin sign into k, so one address would
// stand for another.
func lowerEmail(address string) string {
	lowered := []byte(strings.TrimSpace(address))
	for i, c := range lowered {
		if 'A' <= c && c <= 'Z' {
			lowered[i] = c + 'a' - 'A'
		}
	}
	return string(lowered)
}

// UpdateUser updates a team member's role and/or disabled status inside an
// auth_state-serialized transaction. Enforces the last-admin invariant (409 /
// ErrLastAdmin) and, when disabling, revokes all active sessions for that user,
// the tokens they own and all pending invites for their GitHub account or
// email in one tx.
func (s *Store) UpdateUser(ctx context.Context, id string, role *string, disabled *bool) (User, error) {
	if role == nil && disabled == nil {
		return User{}, errors.New("specify role or disabled")
	}
	if role != nil && !ValidUserRole(*role) {
		return User{}, fmt.Errorf("invalid role %q; must be admin, member, or viewer", *role)
	}
	now := s.now().UTC()
	nowStamp := database.Stamp(now)
	var updated User

	err := s.inTx(ctx, func(tx transaction) error {
		if err := tx.LockAuthState(ctx); err != nil {
			return err
		}
		row, err := tx.GetUser(ctx, id)
		if err != nil {
			return found(err)
		}
		if updated, err = withAccounts(ctx, tx, userFrom(row)); err != nil {
			return err
		}

		nextRole := updated.Role
		if role != nil {
			nextRole = *role
		}
		nextDisabled := updated.DisabledAt != nil
		if disabled != nil {
			nextDisabled = *disabled
		}

		isActiveAdmin := updated.Role == UserRoleAdmin && updated.DisabledAt == nil
		if isActiveAdmin && (nextRole != UserRoleAdmin || nextDisabled) {
			activeAdmins, err := tx.CountActiveUsersWithRole(ctx, UserRoleAdmin)
			if err != nil {
				return err
			}
			if activeAdmins < 2 {
				return ErrLastAdmin
			}
		}

		var disabledAt sql.NullString
		switch {
		case !nextDisabled:
			updated.DisabledAt = nil
		case updated.DisabledAt != nil:
			disabledAt = row.DisabledAt
		default:
			disabledAt = orNull(nowStamp)
			disabledSince := now
			updated.DisabledAt = &disabledSince
		}

		if err := tx.SetUserAccess(ctx, sqlitedb.SetUserAccessParams{Role: nextRole, DisabledAt: disabledAt, UpdatedAt: nowStamp, ID: id}); err != nil {
			return err
		}
		updated.Role = nextRole
		updated.UpdatedAt = now

		disabling := disabled != nil && *disabled
		owned, err := tx.ListActiveTokensOwnedBy(ctx, orNull(id))
		if err != nil {
			return err
		}
		for _, token := range owned {
			if disabling || !mayHold(nextRole, token.Role, token.Scope) {
				if err := s.revoke(ctx, tx, token.ID, token.Name, nowStamp); err != nil {
					return err
				}
			}
		}
		if disabling {
			if err := tx.RevokeSessionsOfUser(ctx, sqlitedb.RevokeSessionsOfUserParams{RevokedAt: orNull(nowStamp), UserID: orNull(id)}); err != nil {
				return err
			}
			if github, ok := updated.Account(GitHubHost); ok {
				if err := tx.RevokeInvitesForGitHubID(ctx, sqlitedb.RevokeInvitesForGitHubIDParams{RevokedAt: orNull(nowStamp), GithubID: github.ID}); err != nil {
					return err
				}
			}
			if updated.Email != "" {
				if err := tx.RevokeInvitesForEmail(ctx, sqlitedb.RevokeInvitesForEmailParams{RevokedAt: orNull(nowStamp), Email: updated.Email}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return User{}, err
	}
	return updated, nil
}

// insertUser stores u and their accounts, created and updated at stamp.
func insertUser(ctx context.Context, tx transaction, u User, stamp string) error {
	err := tx.InsertUser(ctx, sqlitedb.InsertUserParams{
		ID:        u.ID,
		Role:      u.Role,
		Email:     u.Email,
		Name:      u.Name,
		AvatarUrl: u.AvatarURL,
		InvitedBy: u.InvitedBy,
		CreatedAt: stamp,
		UpdatedAt: stamp,
	})
	if err != nil {
		return err
	}
	for _, account := range u.Accounts {
		if err := putAccount(ctx, tx, u.ID, account); err != nil {
			return err
		}
	}
	return nil
}
