package identity

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/database"
)

var (
	// ErrUserDisabled is returned when a disabled user attempts to sign in.
	ErrUserDisabled = errors.New("user account is disabled")
	// ErrNotInvited is returned when an unknown GitHub account has no matching invite.
	ErrNotInvited = errors.New("not invited")
)

// GitHubProfile holds the verified identity returned by GitHub's OAuth APIs.
type GitHubProfile struct {
	ID             string
	Login          string
	Name           string
	AvatarURL      string
	PrimaryEmail   string
	VerifiedEmails []string
}

// GitHubLoginResult describes the outcome of resolving a GitHub OAuth login.
type GitHubLoginResult struct {
	User     User
	Outcome  string // "existing", "bootstrapped", "invited", "denied_disabled", "denied_not_invited"
	InviteID string
}

// sanitizeAvatarURL keeps only https:// URLs <= 512 bytes.
func sanitizeAvatarURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 512 {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return ""
	}
	return raw
}

// ResolveGitHubLogin resolves a verified GitHub OAuth profile inside a single
// transaction locked on auth_state:
//  1. Existing user by immutable github_id -> disabled check or profile refresh.
//  2. One-time bootstrap_admin if auth_state.bootstrapped_at IS NULL.
//  3. Matching pending unexpired invite (specific inviteID if set, else auto-match).
//  4. Otherwise denied (ErrNotInvited).
func (s *Store) ResolveGitHubLogin(ctx context.Context, profile GitHubProfile, bootstrapAdmin, inviteID string) (GitHubLoginResult, error) {
	if strings.TrimSpace(profile.ID) == "" || strings.TrimSpace(profile.Login) == "" {
		return GitHubLoginResult{}, errors.New("github profile requires id and login")
	}
	login := strings.TrimSpace(profile.Login)
	loginLower := strings.ToLower(login)
	displayName := truncateField(profile.Name, 256)
	avatarURL := sanitizeAvatarURL(profile.AvatarURL)
	primaryEmail := strings.ToLower(strings.TrimSpace(profile.PrimaryEmail))
	verifiedEmails := make([]string, 0, len(profile.VerifiedEmails))
	for _, em := range profile.VerifiedEmails {
		em = strings.ToLower(strings.TrimSpace(em))
		if em != "" && !slices.Contains(verifiedEmails, em) {
			verifiedEmails = append(verifiedEmails, em)
		}
	}
	if primaryEmail != "" && !slices.Contains(verifiedEmails, primaryEmail) {
		primaryEmail = ""
	}
	if primaryEmail == "" && len(verifiedEmails) > 0 {
		primaryEmail = verifiedEmails[0]
	}

	now := s.now().UTC()
	nowStamp := database.Stamp(now)
	var result GitHubLoginResult
	var retErr error

	err := s.inTx(ctx, func(tx querier) error {
		// Serialize bootstrap/invite provisioning on the singleton auth_state row.
		if _, err := tx.ExecContext(ctx, `UPDATE auth_state SET id = id WHERE id = 1`); err != nil {
			return err
		}

		// 1. Existing user lookup strictly by immutable numeric github_id.
		var (
			u          User
			disabled   sql.NullString
			createdStr string
			updatedStr string
		)
		err := tx.QueryRowContext(ctx, `
			SELECT id, role, github_id, github_login, email, name, avatar_url, invited_by, disabled_at, created_at, updated_at
			FROM users WHERE github_id = ?`,
			profile.ID,
		).Scan(&u.ID, &u.Role, &u.GitHubID, &u.GitHubLogin, &u.Email, &u.Name, &u.AvatarURL, &u.InvitedBy, &disabled, &createdStr, &updatedStr)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			u.DisabledAt = database.ParseTime(disabled)
			u.CreatedAt = *database.ParseTime(sql.NullString{String: createdStr, Valid: true})
			u.UpdatedAt = *database.ParseTime(sql.NullString{String: updatedStr, Valid: true})
			if u.DisabledAt != nil {
				result = GitHubLoginResult{User: u, Outcome: "denied_disabled"}
				retErr = ErrUserDisabled
				return nil
			}
			// Active user: refresh profile fields (never overwrite role or consume invite).
			emailToStore := u.Email
			if primaryEmail != "" {
				emailToStore = primaryEmail
			}
			if _, err := tx.ExecContext(ctx, `
				UPDATE users SET github_login=?, email=?, name=?, avatar_url=?, updated_at=?
				WHERE id=?`,
				login, emailToStore, displayName, avatarURL, nowStamp, u.ID,
			); err != nil {
				return err
			}
			u.GitHubLogin = login
			u.Email = emailToStore
			u.Name = displayName
			u.AvatarURL = avatarURL
			u.UpdatedAt = now
			result = GitHubLoginResult{User: u, Outcome: "existing"}
			return nil
		}

		// 2. One-time bootstrap check via auth_state.bootstrapped_at.
		var bootstrappedAt sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT bootstrapped_at FROM auth_state WHERE id = 1`).Scan(&bootstrappedAt); err != nil {
			return err
		}
		if !bootstrappedAt.Valid && bootstrapAdmin != "" && strings.EqualFold(bootstrapAdmin, "github:"+loginLower) {
			idHex, err := randomHex(16)
			if err != nil {
				return err
			}
			u = User{
				ID:          "usr_" + idHex,
				Role:        UserRoleAdmin,
				GitHubID:    profile.ID,
				GitHubLogin: login,
				Email:       primaryEmail,
				Name:        displayName,
				AvatarURL:   avatarURL,
				InvitedBy:   "bootstrap",
				CreatedAt:   now,
				UpdatedAt:   now,
			}
			if _, err := tx.ExecContext(ctx, `UPDATE auth_state SET bootstrapped_at=? WHERE id=1 AND bootstrapped_at IS NULL`, nowStamp); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO users(id, role, github_id, github_login, email, name, avatar_url, invited_by, created_at, updated_at)
				VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				u.ID, u.Role, u.GitHubID, u.GitHubLogin, u.Email, u.Name, u.AvatarURL, u.InvitedBy, nowStamp, nowStamp,
			); err != nil {
				return err
			}
			result = GitHubLoginResult{User: u, Outcome: "bootstrapped"}
			return nil
		}

		// 3. Pending unexpired invite matching.
		var matched *Invite
		if inviteID != "" {
			var inv Invite
			err := tx.QueryRowContext(ctx, `
				SELECT id, role, github_login, email, created_by
				FROM invites
				WHERE id=? AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > ?`,
				inviteID, nowStamp,
			).Scan(&inv.ID, &inv.Role, &inv.GitHubLogin, &inv.Email, &inv.CreatedBy)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil && inviteMatchesProfile(inv, loginLower, verifiedEmails) {
				matched = &inv
			}
		} else {
			rows, err := tx.QueryContext(ctx, `
				SELECT id, role, github_login, email, created_by
				FROM invites
				WHERE accepted_at IS NULL AND revoked_at IS NULL AND expires_at > ?
				ORDER BY created_at DESC, id DESC`,
				nowStamp,
			)
			if err != nil {
				return err
			}
			for rows.Next() {
				var inv Invite
				if err := rows.Scan(&inv.ID, &inv.Role, &inv.GitHubLogin, &inv.Email, &inv.CreatedBy); err != nil {
					rows.Close()
					return err
				}
				if inviteMatchesProfile(inv, loginLower, verifiedEmails) {
					found := inv
					matched = &found
					break
				}
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()
		}

		if matched == nil {
			result = GitHubLoginResult{Outcome: "denied_not_invited"}
			retErr = ErrNotInvited
			return nil
		}

		idHex, err := randomHex(16)
		if err != nil {
			return err
		}
		u = User{
			ID:          "usr_" + idHex,
			Role:        matched.Role,
			GitHubID:    profile.ID,
			GitHubLogin: login,
			Email:       primaryEmail,
			Name:        displayName,
			AvatarURL:   avatarURL,
			InvitedBy:   matched.CreatedBy,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO users(id, role, github_id, github_login, email, name, avatar_url, invited_by, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			u.ID, u.Role, u.GitHubID, u.GitHubLogin, u.Email, u.Name, u.AvatarURL, u.InvitedBy, nowStamp, nowStamp,
		); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE invites SET accepted_by=?, accepted_at=? WHERE id=?`, u.ID, nowStamp, matched.ID); err != nil {
			return err
		}
		result = GitHubLoginResult{User: u, Outcome: "invited", InviteID: matched.ID}
		return nil
	})
	if err != nil {
		return GitHubLoginResult{}, err
	}
	return result, retErr
}
