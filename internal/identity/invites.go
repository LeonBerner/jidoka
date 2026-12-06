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

	err = s.inTx(ctx, func(tx querier) error {
		// Serialize invite mutations against concurrent invites, logins, and user disables.
		if _, err := tx.ExecContext(ctx, `UPDATE auth_state SET id = id WHERE id = 1`); err != nil {
			return err
		}
		var existing int
		if githubLogin != "" {
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE LOWER(github_login) = ?`, githubLogin).Scan(&existing); err != nil {
				return err
			}
		} else {
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE LOWER(email) = ?`, email).Scan(&existing); err != nil {
				return err
			}
		}
		if existing > 0 {
			return ErrInviteConflict
		}
		// Revoke any prior pending invite for the same target.
		if githubLogin != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE invites SET revoked_at=? WHERE github_login=? AND accepted_at IS NULL AND revoked_at IS NULL`, nowStamp, githubLogin); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `UPDATE invites SET revoked_at=? WHERE email=? AND accepted_at IS NULL AND revoked_at IS NULL`, nowStamp, email); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO invites(id, role, github_login, email, token_hash, created_by, expires_at, created_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
			id, role, githubLogin, email, hashToken(secret), createdBy, expStamp, nowStamp,
		)
		return err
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
	nowStamp := database.Stamp(s.now().UTC())
	rows, err := s.q().QueryContext(ctx, `
		SELECT id, role, github_login, email, created_by, expires_at, created_at
		FROM invites
		WHERE accepted_at IS NULL AND revoked_at IS NULL AND expires_at > ?
		ORDER BY created_at DESC, id DESC`,
		nowStamp,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	invites := []Invite{}
	for rows.Next() {
		var inv Invite
		var expStr, createdStr string
		if err := rows.Scan(&inv.ID, &inv.Role, &inv.GitHubLogin, &inv.Email, &inv.CreatedBy, &expStr, &createdStr); err != nil {
			return nil, err
		}
		inv.ExpiresAt = *database.ParseTime(sql.NullString{String: expStr, Valid: true})
		inv.CreatedAt = *database.ParseTime(sql.NullString{String: createdStr, Valid: true})
		invites = append(invites, inv)
	}
	return invites, rows.Err()
}

// RevokeInvite revokes a pending invite by ID.
func (s *Store) RevokeInvite(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx querier) error {
		if _, err := tx.ExecContext(ctx, `UPDATE auth_state SET id = id WHERE id = 1`); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE invites SET revoked_at=? WHERE id=? AND accepted_at IS NULL AND revoked_at IS NULL`, database.Stamp(s.now().UTC()), id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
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
	err = s.inTx(ctx, func(tx querier) error {
		if _, err := tx.ExecContext(ctx, `UPDATE auth_state SET id = id WHERE id = 1`); err != nil {
			return err
		}
		var createdStr string
		err := tx.QueryRowContext(ctx, `
			SELECT id, role, github_login, email, created_by, created_at
			FROM invites
			WHERE id=? AND accepted_at IS NULL AND revoked_at IS NULL`,
			id,
		).Scan(&inv.ID, &inv.Role, &inv.GitHubLogin, &inv.Email, &inv.CreatedBy, &createdStr)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE invites SET token_hash=?, expires_at=? WHERE id=?`, hashToken(secret), database.Stamp(exp), id); err != nil {
			return err
		}
		inv.CreatedAt = *database.ParseTime(sql.NullString{String: createdStr, Valid: true})
		inv.ExpiresAt = exp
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
	nowStamp := database.Stamp(s.now().UTC())
	var inv Invite
	var expStr, createdStr string
	err := s.q().QueryRowContext(ctx, `
		SELECT id, role, github_login, email, created_by, expires_at, created_at
		FROM invites
		WHERE token_hash=? AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > ?`,
		hashToken(secret), nowStamp,
	).Scan(&inv.ID, &inv.Role, &inv.GitHubLogin, &inv.Email, &inv.CreatedBy, &expStr, &createdStr)
	if errors.Is(err, sql.ErrNoRows) {
		return Invite{}, ErrNotFound
	}
	if err != nil {
		return Invite{}, err
	}
	inv.ExpiresAt = *database.ParseTime(sql.NullString{String: expStr, Valid: true})
	inv.CreatedAt = *database.ParseTime(sql.NullString{String: createdStr, Valid: true})
	return inv, nil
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
