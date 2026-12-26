package controlplane

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/platform/redirect"
)

const (
	oauthCookie = "tsune_oauth"

	defaultGitHubOAuthBase = "https://github.com"
	defaultGitHubAPIBase   = "https://api.github.com"
)

func newGitHubClient() *http.Client { return &http.Client{Timeout: 10 * time.Second} }

func randomBase64URL(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func pkceS256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func sanitizeReturnTo(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "/"
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '\\' || c < 0x20 || c == 0x7f {
			return "/"
		}
	}
	return raw
}

func (s *Server) githubOAuthStart(w http.ResponseWriter, r *http.Request) {
	cfg := s.state().config
	if err := s.auth.allowSignIn(r.Context(), r); err != nil {
		s.writeSignInRefusal(w, r, err)
		return
	}
	if !cfg.Auth.GitHub.Enabled {
		writeError(w, http.StatusNotFound, errors.New("GitHub OAuth is not enabled on this instance"))
		return
	}
	returnTo := sanitizeReturnTo(r.URL.Query().Get("return_to"))

	var inviteID string
	if existing, ok := readCookie(oauthCookie, cfg, r); ok {
		if prepared, err := s.identity.ConsumeOAuthTransaction(r.Context(), existing); err == nil && prepared.InviteID != "" {
			inviteID = prepared.InviteID
		}
	}

	state, err := randomBase64URL(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.internal(r.URL.Path, err))
		return
	}
	verifier, err := randomBase64URL(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.internal(r.URL.Path, err))
		return
	}
	cookieSecret, err := s.identity.CreateOAuthTransaction(r.Context(), "github", state, verifier, returnTo, inviteID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.internal(r.URL.Path, err))
		return
	}
	http.SetCookie(w, s.auth.cookie(oauthCookie, r, cookieSecret, identity.OAuthTransactionTTL))

	params := url.Values{
		"client_id":             {cfg.Auth.GitHub.ClientID},
		"redirect_uri":          {githubCallbackURL(cfg)},
		"scope":                 {"read:user user:email"},
		"state":                 {state},
		"code_challenge":        {pkceS256Challenge(verifier)},
		"code_challenge_method": {"S256"},
	}
	http.Redirect(w, r, s.githubOAuthBase+"/login/oauth/authorize?"+params.Encode(), http.StatusFound)
}

func (s *Server) githubOAuthCallback(w http.ResponseWriter, r *http.Request) {
	cfg := s.state().config
	if err := s.auth.allowSignIn(r.Context(), r); err != nil {
		s.writeSignInRefusal(w, r, err)
		return
	}
	if !cfg.Auth.GitHub.Enabled {
		writeError(w, http.StatusNotFound, errors.New("GitHub OAuth is not enabled on this instance"))
		return
	}
	cookieSecret, hasCookie := readCookie(oauthCookie, cfg, r)
	http.SetCookie(w, s.auth.cookie(oauthCookie, r, "", -time.Second))

	if errParam := strings.TrimSpace(r.URL.Query().Get("error")); errParam != "" {
		if hasCookie {
			_, _ = s.identity.ConsumeOAuthTransaction(r.Context(), cookieSecret)
		}
		s.auditLog.Record(r, "auth.login.denied", "", "", "github", "denied", slog.String("reason", "oauth_denied"))
		http.Redirect(w, r, "/#/sign-in?error=oauth_denied", http.StatusFound)
		return
	}
	if !hasCookie {
		s.auditLog.Record(r, "auth.login.denied", "", "", "github", "denied", slog.String("reason", "missing_transaction"))
		http.Redirect(w, r, "/#/sign-in?error=oauth_failed", http.StatusFound)
		return
	}
	tx, err := s.identity.ConsumeOAuthTransaction(r.Context(), cookieSecret)
	if err != nil || tx.State == "" || tx.PKCEVerifier == "" {
		s.auditLog.Record(r, "auth.login.denied", "", "", "github", "denied", slog.String("reason", "invalid_transaction"))
		http.Redirect(w, r, "/#/sign-in?error=oauth_failed", http.StatusFound)
		return
	}
	gotState := r.URL.Query().Get("state")
	if subtle.ConstantTimeCompare([]byte(gotState), []byte(tx.State)) != 1 {
		s.auditLog.Record(r, "auth.login.denied", "", "", "github", "denied", slog.String("reason", "state_mismatch"))
		http.Redirect(w, r, "/#/sign-in?error=oauth_failed", http.StatusFound)
		return
	}
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		s.auditLog.Record(r, "auth.login.denied", "", "", "github", "denied", slog.String("reason", "missing_code"))
		http.Redirect(w, r, "/#/sign-in?error=oauth_failed", http.StatusFound)
		return
	}

	profile, err := s.fetchGitHubOAuthProfile(r.Context(), cfg, code, tx.PKCEVerifier)
	if err != nil {
		s.auditLog.Record(r, "auth.login.denied", "", "", "github", "denied", slog.String("reason", "oauth_exchange_failed"))
		http.Redirect(w, r, "/#/sign-in?error=oauth_failed", http.StatusFound)
		return
	}

	resolved, err := s.identity.ResolveGitHubLogin(r.Context(), profile, cfg.Auth.BootstrapAdmin, tx.InviteID)
	if errors.Is(err, identity.ErrUserDisabled) {
		s.auditLog.Record(r, "auth.login.denied", resolved.User.ID, resolved.User.GitHubLogin(), "github:"+profile.Login, "denied", slog.String("reason", "disabled"))
		http.Redirect(w, r, "/#/sign-in?error=disabled", http.StatusFound)
		return
	}
	if errors.Is(err, identity.ErrNotInvited) {
		s.auditLog.Record(r, "auth.login.denied", "", profile.Login, "github:"+profile.Login, "denied", slog.String("reason", "not_invited"))
		http.Redirect(w, r, "/#/sign-in?error=not_invited", http.StatusFound)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.internal(r.URL.Path, err))
		return
	}

	sessionSecret, _, err := s.identity.CreateUserSession(r.Context(), resolved.User.ID, r.UserAgent(), s.auth.clientIP(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.internal(r.URL.Path, err))
		return
	}
	http.SetCookie(w, s.auth.cookie(sessionCookie, r, sessionSecret, sessionMaxAge))

	switch resolved.Outcome {
	case "bootstrapped":
		s.auditLog.Record(r, "member.bootstrapped", resolved.User.ID, resolved.User.GitHubLogin(), resolved.User.ID, "succeeded", slog.String("role", resolved.User.Role))
	case "invited":
		s.auditLog.Record(r, "invite.accepted", resolved.User.ID, resolved.User.GitHubLogin(), resolved.InviteID, "succeeded", slog.String("role", resolved.User.Role))
	}
	s.auditLog.Record(r, "auth.login.succeeded", resolved.User.ID, resolved.User.GitHubLogin(), resolved.User.ID, "succeeded", slog.String("method", "github"))

	http.Redirect(w, r, sanitizeReturnTo(tx.ReturnTo), http.StatusFound)
}

func githubCallbackURL(cfg config.Config) string {
	return strings.TrimRight(cfg.Server.PublicURL, "/") + "/auth/github/callback"
}

// githubJSON decodes the answer into out only when its status is 200.
func githubJSON(client *http.Client, request *http.Request, accept string, limit int64, out any) (status int, err error) {
	request.Header.Set("Accept", accept)
	request.Header.Set("User-Agent", "tsune")
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return response.StatusCode, nil
	}
	return response.StatusCode, json.NewDecoder(io.LimitReader(response.Body, limit)).Decode(out)
}

// The access token is never stored or logged.
func (s *Server) githubAccessToken(ctx context.Context, cfg config.Config, code, pkceVerifier string) (string, error) {
	form := url.Values{
		"client_id":     {cfg.Auth.GitHub.ClientID},
		"client_secret": {cfg.Auth.GitHub.ClientSecret},
		"code":          {code},
		"redirect_uri":  {githubCallbackURL(cfg)},
		"code_verifier": {pkceVerifier},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.githubOAuthBase+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := *s.oauthHTTPClient
	client.CheckRedirect = redirect.WithinAddress
	var answer struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	status, err := githubJSON(&client, request, "application/json", 64<<10, &answer)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("github token exchange status %d", status)
	}
	if answer.Error != "" || answer.AccessToken == "" {
		return "", errors.New("github token exchange returned no access_token")
	}
	return answer.AccessToken, nil
}

func (s *Server) fetchGitHubOAuthProfile(ctx context.Context, cfg config.Config, code, pkceVerifier string) (identity.GitHubProfile, error) {
	accessToken, err := s.githubAccessToken(ctx, cfg, code, pkceVerifier)
	if err != nil {
		return identity.GitHubProfile{}, err
	}
	get := func(path string, limit int64, out any) (int, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.githubAPIBase+path, nil)
		if err != nil {
			return 0, err
		}
		request.Header.Set("Authorization", "Bearer "+accessToken)
		return githubJSON(s.oauthHTTPClient, request, "application/vnd.github+json", limit, out)
	}

	// The email in GET /user is unverified, so it is ignored.
	var user struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		AvatarURL string `json:"avatar_url"`
	}
	status, err := get("/user", 128<<10, &user)
	if err != nil {
		return identity.GitHubProfile{}, err
	}
	if status != http.StatusOK {
		return identity.GitHubProfile{}, fmt.Errorf("github /user status %d", status)
	}
	if user.ID <= 0 || strings.TrimSpace(user.Login) == "" {
		return identity.GitHubProfile{}, errors.New("github /user missing id or login")
	}
	profile := identity.GitHubProfile{
		ID:        strconv.FormatInt(user.ID, 10),
		Login:     user.Login,
		Name:      user.Name,
		AvatarURL: user.AvatarURL,
	}

	// A status other than 200 leaves the profile with no email.
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if _, err := get("/user/emails", 256<<10, &emails); err != nil {
		return identity.GitHubProfile{}, err
	}
	for _, email := range emails {
		address := strings.TrimSpace(email.Email)
		if !email.Verified || address == "" {
			continue
		}
		profile.VerifiedEmails = append(profile.VerifiedEmails, address)
		if email.Primary && profile.PrimaryEmail == "" {
			profile.PrimaryEmail = address
		}
	}
	return profile, nil
}
