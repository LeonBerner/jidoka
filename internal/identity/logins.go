package identity

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/identity/internal/sqlitedb"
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

	err := s.inTx(ctx, func(tx transaction) error {
		if err := tx.LockAuthState(ctx); err != nil {
			return err
		}

		row, err := tx.GetUserByGitHubID(ctx, orNull(profile.ID))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			u := userFrom(row)
			if u.DisabledAt != nil {
				result = GitHubLoginResult{User: u, Outcome: "denied_disabled"}
				retErr = ErrUserDisabled
				return nil
			}
			emailToStore := u.Email
			if primaryEmail != "" {
				emailToStore = primaryEmail
			}
			if err := tx.RefreshUserProfile(ctx, sqlitedb.RefreshUserProfileParams{
				GithubLogin: login,
				Email:       emailToStore,
				Name:        displayName,
				AvatarUrl:   avatarURL,
				UpdatedAt:   nowStamp,
				ID:          u.ID,
			}); err != nil {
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

		bootstrappedAt, err := tx.GetBootstrappedAt(ctx)
		if err != nil {
			return err
		}
		if !bootstrappedAt.Valid && bootstrapAdmin != "" && strings.EqualFold(bootstrapAdmin, "github:"+loginLower) {
			idHex, err := randomHex(16)
			if err != nil {
				return err
			}
			u := User{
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
			if err := tx.MarkBootstrapped(ctx, orNull(nowStamp)); err != nil {
				return err
			}
			if err := insertUser(ctx, tx, u, nowStamp); err != nil {
				return err
			}
			result = GitHubLoginResult{User: u, Outcome: "bootstrapped"}
			return nil
		}

		var matched *Invite
		if inviteID != "" {
			row, err := tx.GetOpenInvite(ctx, sqlitedb.GetOpenInviteParams{ID: inviteID, Now: nowStamp})
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil {
				if inv := openInviteFrom(sqlitedb.ListOpenInvitesRow(row)); inviteMatchesProfile(inv, loginLower, verifiedEmails) {
					matched = &inv
				}
			}
		} else {
			rows, err := tx.ListOpenInvites(ctx, nowStamp)
			if err != nil {
				return err
			}
			for _, row := range rows {
				if inv := openInviteFrom(row); inviteMatchesProfile(inv, loginLower, verifiedEmails) {
					matched = &inv
					break
				}
			}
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
		u := User{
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
		if err := insertUser(ctx, tx, u, nowStamp); err != nil {
			return err
		}
		if err := tx.AcceptInvite(ctx, sqlitedb.AcceptInviteParams{AcceptedBy: orNull(u.ID), AcceptedAt: orNull(nowStamp), ID: matched.ID}); err != nil {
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
