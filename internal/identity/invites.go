package identity

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/identity/internal/sqlitedb"
)

const (
	// InvitePrefix prefixes opaque one-time invite URL fragment secrets.
	InvitePrefix = "minv_"

	// InviteTTL is how long an invite link remains valid.
	InviteTTL = 7 * 24 * time.Hour
)

// ErrInviteConflict is returned when creating an invite for a target that
// already belongs to an active or disabled user.
var ErrInviteConflict = errors.New("a user matching this target already exists")

// Invite is a pending or completed targeted team invitation.
type Invite struct {
	ID          string     `json:"id"`
	Role        string     `json:"role"`
	GitHubLogin string     `json:"github_login,omitempty"`
	Email       string     `json:"email,omitempty"`
	CreatedBy   string     `json:"created_by"`
	ExpiresAt   time.Time  `json:"expires_at"`
	AcceptedBy  string     `json:"accepted_by,omitempty"`
	AcceptedAt  *time.Time `json:"accepted_at,omitempty"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

// inviteFrom reads an invite the queries return with its dates. Queries that
// select the same columns return structs of their own, which convert to this one.
func inviteFrom(row sqlitedb.ListPendingInvitesRow) Invite {
	return Invite{
		ID:          row.ID,
		Role:        row.Role,
		GitHubLogin: row.GithubLogin,
		Email:       row.Email,
		CreatedBy:   row.CreatedBy,
		ExpiresAt:   parseStamp(row.ExpiresAt),
		CreatedAt:   parseStamp(row.CreatedAt),
	}
}

// openInviteFrom reads an invite the queries return without its dates.
func openInviteFrom(row sqlitedb.ListOpenInvitesRow) Invite {
	return Invite{ID: row.ID, Role: row.Role, GitHubLogin: row.GithubLogin, Email: row.Email, CreatedBy: row.CreatedBy}
}

// CreateInvite creates a targeted invite for either a GitHub handle OR an email
// address (never both, never neither). If an active or disabled user already
// matches the target, ErrInviteConflict is returned. Any prior pending invite
// for the same target is atomically revoked.
func (s *Store) CreateInvite(ctx context.Context, role, githubLogin, email, createdBy string) (Invite, string, error) {
	if !ValidUserRole(role) {
		return Invite{}, "", fmt.Errorf("invalid role %q; must be admin, member, or viewer", role)
	}
	githubLogin = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(githubLogin), "@"))
	email = strings.ToLower(strings.TrimSpace(email))
	if (githubLogin == "" && email == "") || (githubLogin != "" && email != "") {
		return Invite{}, "", errors.New("specify exactly one of github_login or email")
	}
	if githubLogin != "" && strings.ContainsAny(githubLogin, " \t\r\n/") {
		return Invite{}, "", errors.New("invalid github_login")
	}
	if email != "" && (!strings.Contains(email, "@") || strings.ContainsAny(email, " \t\r\n")) {
		return Invite{}, "", errors.New("invalid email address")
	}
	if strings.TrimSpace(createdBy) == "" {
		createdBy = "cli"
	}

	idHex, err := randomHex(16)
	if err != nil {
		return Invite{}, "", err
	}
	secretHex, err := randomHex(32)
	if err != nil {
		return Invite{}, "", err
	}
	id := "inv_" + idHex
	secret := InvitePrefix + secretHex
	now := s.now().UTC()
	exp := now.Add(InviteTTL)
	nowStamp := database.Stamp(now)
	expStamp := database.Stamp(exp)

	err = s.inTx(ctx, func(tx transaction) error {
		if err := tx.LockAuthState(ctx); err != nil {
			return err
		}
		var existing int64
		var err error
		if githubLogin != "" {
			existing, err = tx.CountUsersByGitHubLogin(ctx, githubLogin)
		} else {
			existing, err = tx.CountUsersByEmail(ctx, email)
		}
		if err != nil {
			return err
		}
		if existing > 0 {
			return ErrInviteConflict
		}
		if githubLogin != "" {
			err = tx.RevokeInvitesForGitHubLogin(ctx, sqlitedb.RevokeInvitesForGitHubLoginParams{RevokedAt: orNull(nowStamp), GithubLogin: githubLogin})
		} else {
			err = tx.RevokeInvitesForEmail(ctx, sqlitedb.RevokeInvitesForEmailParams{RevokedAt: orNull(nowStamp), Email: email})
		}
		if err != nil {
			return err
		}
		return tx.InsertInvite(ctx, sqlitedb.InsertInviteParams{
			ID:          id,
			Role:        role,
			GithubLogin: githubLogin,
			Email:       email,
			TokenHash:   hashToken(secret),
			CreatedBy:   createdBy,
			ExpiresAt:   expStamp,
			CreatedAt:   nowStamp,
		})
	})
	if err != nil {
		return Invite{}, "", err
	}
	return Invite{
		ID:          id,
		Role:        role,
		GitHubLogin: githubLogin,
		Email:       email,
		CreatedBy:   createdBy,
		ExpiresAt:   exp,
		CreatedAt:   now,
	}, secret, nil
}

// ListPendingInvites returns unexpired, unaccepted, unrevoked invites, newest first.
func (s *Store) ListPendingInvites(ctx context.Context) ([]Invite, error) {
	rows, err := s.pool.ListPendingInvites(ctx, database.Stamp(s.now().UTC()))
	if err != nil {
		return nil, err
	}
	invites := make([]Invite, 0, len(rows))
	for _, row := range rows {
		invites = append(invites, inviteFrom(row))
	}
	return invites, nil
}

// RevokeInvite revokes a pending invite by ID.
func (s *Store) RevokeInvite(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx transaction) error {
		if err := tx.LockAuthState(ctx); err != nil {
			return err
		}
		revoked, err := tx.RevokeInvite(ctx, sqlitedb.RevokeInviteParams{RevokedAt: orNull(database.Stamp(s.now().UTC())), ID: id})
		if err != nil {
			return err
		}
		if revoked == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// RegenerateInvite rotates an unexpired pending invite's secret and extends
// its expiry by InviteTTL, returning the updated Invite and new one-time secret.
func (s *Store) RegenerateInvite(ctx context.Context, id string) (Invite, string, error) {
	secretHex, err := randomHex(32)
	if err != nil {
		return Invite{}, "", err
	}
	secret := InvitePrefix + secretHex
	now := s.now().UTC()
	exp := now.Add(InviteTTL)
	var inv Invite
	err = s.inTx(ctx, func(tx transaction) error {
		if err := tx.LockAuthState(ctx); err != nil {
			return err
		}
		row, err := tx.GetUnansweredInvite(ctx, id)
		if err != nil {
			return found(err)
		}
		if err := tx.RotateInviteSecret(ctx, sqlitedb.RotateInviteSecretParams{TokenHash: hashToken(secret), ExpiresAt: database.Stamp(exp), ID: id}); err != nil {
			return err
		}
		inv = Invite{
			ID:          row.ID,
			Role:        row.Role,
			GitHubLogin: row.GithubLogin,
			Email:       row.Email,
			CreatedBy:   row.CreatedBy,
			ExpiresAt:   exp,
			CreatedAt:   parseStamp(row.CreatedAt),
		}
		return nil
	})
	if err != nil {
		return Invite{}, "", err
	}
	return inv, secret, nil
}

// ValidateInviteSecret checks a one-time invite secret from /#/invite#<secret>.
func (s *Store) ValidateInviteSecret(ctx context.Context, secret string) (Invite, error) {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return Invite{}, ErrNotFound
	}
	row, err := s.pool.GetInviteBySecretHash(ctx, sqlitedb.GetInviteBySecretHashParams{TokenHash: hashToken(secret), Now: database.Stamp(s.now().UTC())})
	if err != nil {
		return Invite{}, found(err)
	}
	return inviteFrom(sqlitedb.ListPendingInvitesRow(row)), nil
}

func inviteMatchesProfile(inv Invite, loginLower string, verifiedEmails []string) bool {
	if inv.GitHubLogin != "" {
		return strings.EqualFold(inv.GitHubLogin, loginLower)
	}
	if inv.Email != "" {
		return slices.Contains(verifiedEmails, strings.ToLower(inv.Email))
	}
	return false
}
