package identity

import (
	"context"
	"database/sql"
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

// Invite is a pending or completed targeted team invitation. An invite for a
// GitHub account is for its ID. GitHubLogin is the login the account had when
// the invite was made, to show who it is for.
type Invite struct {
	ID          string     `json:"id"`
	Role        string     `json:"role"`
	GitHubID    string     `json:"github_id,omitempty"`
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
		GitHubID:    row.GithubID,
		GitHubLogin: row.GithubLogin,
		Email:       row.Email,
		CreatedBy:   row.CreatedBy,
		ExpiresAt:   parseStamp(row.ExpiresAt),
		CreatedAt:   parseStamp(row.CreatedAt),
	}
}

// CreateInvite creates a targeted invite for either a GitHub account OR an
// email address (never both, never neither). FindGitHubAccount finds the
// account for a login. If an active or disabled user already matches the
// target, ErrInviteConflict is returned. Any prior pending invite for the same
// target is atomically revoked.
func (s *Store) CreateInvite(ctx context.Context, role string, github GitHubAccount, email, createdBy string) (Invite, string, error) {
	if !ValidUserRole(role) {
		return Invite{}, "", fmt.Errorf("invalid role %q; must be admin, member, or viewer", role)
	}
	email = lowerEmail(email)
	if (github.ID == "" && email == "") || (github.ID != "" && email != "") {
		return Invite{}, "", errors.New("specify exactly one of github_login or email")
	}
	if github.ID != "" && github.Login == "" {
		return Invite{}, "", errors.New("a GitHub account needs its login")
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
		taken, err := inviteTargetTaken(ctx, tx, github.ID, email)
		if err != nil {
			return err
		}
		if taken {
			return ErrInviteConflict
		}
		if github.ID != "" {
			err = tx.RevokeInvitesForGitHubID(ctx, sqlitedb.RevokeInvitesForGitHubIDParams{RevokedAt: orNull(nowStamp), GithubID: github.ID})
		} else {
			err = tx.RevokeInvitesForEmail(ctx, sqlitedb.RevokeInvitesForEmailParams{RevokedAt: orNull(nowStamp), Email: email})
		}
		if err != nil {
			return err
		}
		return tx.InsertInvite(ctx, sqlitedb.InsertInviteParams{
			ID:          id,
			Role:        role,
			GithubID:    github.ID,
			GithubLogin: github.Login,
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
		GitHubID:    github.ID,
		GitHubLogin: github.Login,
		Email:       email,
		CreatedBy:   createdBy,
		ExpiresAt:   exp,
		CreatedAt:   now,
	}, secret, nil
}

// inviteTargetTaken reports whether a person already has the GitHub account
// with githubID, or, for an invite by email, the email.
func inviteTargetTaken(ctx context.Context, tx transaction, githubID, email string) (bool, error) {
	if githubID == "" {
		existing, err := tx.CountUsersByEmail(ctx, email)
		return existing > 0, err
	}
	_, err := tx.GetAccountHolder(ctx, sqlitedb.GetAccountHolderParams{Host: GitHubHost, AccountID: githubID})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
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
			GitHubID:    row.GithubID,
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

// inviteMatchesProfile reports whether the account signing in is the one the
// invite is for: the same GitHub account, by ID, or one with the invited email
// verified.
func inviteMatchesProfile(inv Invite, githubID string, verifiedEmails []string) bool {
	switch {
	case inv.GitHubID != "":
		return inv.GitHubID == githubID
	case inv.Email != "":
		return slices.Contains(verifiedEmails, lowerEmail(inv.Email))
	}
	return false
}
