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
	ID          string     `json:"id"`
	Role        string     `json:"role"`
	GitHubID    string     `json:"-"`
	GitHubLogin string     `json:"github_login"`
	Email       string     `json:"email"`
	Name        string     `json:"name"`
	AvatarURL   string     `json:"avatar_url"`
	InvitedBy   string     `json:"invited_by,omitempty"`
	DisabledAt  *time.Time `json:"disabled_at"`
	LastSeenAt  *time.Time `json:"last_seen_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at,omitempty"`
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
	return !row.DisabledAt.Valid && AllowsScope(RoleOperator, RoleToScope(row.Role), ScopeRun), nil
}

func userFrom(row sqlitedb.User) User {
	return User{
		ID:          row.ID,
		Role:        row.Role,
		GitHubID:    row.GithubID.String,
		GitHubLogin: row.GithubLogin,
		Email:       row.Email,
		Name:        row.Name,
		AvatarURL:   row.AvatarUrl,
		InvitedBy:   row.InvitedBy,
		DisabledAt:  database.ParseTime(row.DisabledAt),
		CreatedAt:   parseStamp(row.CreatedAt),
		UpdatedAt:   parseStamp(row.UpdatedAt),
	}
}

// ListUsers returns all team members ordered active first, then oldest first,
// along with each member's most recent session activity timestamp.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.pool.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	users := make([]User, 0, len(rows))
	for _, row := range rows {
		user := userFrom(row.User)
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
	row, err := s.pool.GetUserByIDOrLogin(ctx, key)
	if err != nil {
		return User{}, found(err)
	}
	return userFrom(row), nil
}

// ErrSeveralUsers means more than one active member has the email asked for,
// so it names nobody.
var ErrSeveralUsers = errors.New("more than one member has this email")

// UserByGitHubID returns the member with that GitHub user ID.
func (s *Store) UserByGitHubID(ctx context.Context, id string) (User, error) {
	row, err := s.pool.GetUserByGitHubID(ctx, orNull(id))
	if err != nil {
		return User{}, found(err)
	}
	return userFrom(row), nil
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
	return userFrom(rows[0]), nil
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
		updated = userFrom(row)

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
			if updated.GitHubID != "" {
				if err := tx.RevokeInvitesForGitHubID(ctx, sqlitedb.RevokeInvitesForGitHubIDParams{RevokedAt: orNull(nowStamp), GithubID: updated.GitHubID}); err != nil {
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

// insertUser stores u, created and updated at stamp.
func insertUser(ctx context.Context, tx transaction, u User, stamp string) error {
	return tx.InsertUser(ctx, sqlitedb.InsertUserParams{
		ID:          u.ID,
		Role:        u.Role,
		GithubID:    orNull(u.GitHubID),
		GithubLogin: u.GitHubLogin,
		Email:       u.Email,
		Name:        u.Name,
		AvatarUrl:   u.AvatarURL,
		InvitedBy:   u.InvitedBy,
		CreatedAt:   stamp,
		UpdatedAt:   stamp,
	})
}
