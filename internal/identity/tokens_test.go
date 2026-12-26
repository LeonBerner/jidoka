package identity

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/database"
)

func TestAnExpiringTokenStopsWorkingAndIsPruned(t *testing.T) {
	store, now := openAuthTestStore(t)
	ctx := t.Context()
	token, err := store.CreateExpiringToken(ctx, "reload-1", RoleOperator, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := store.Authenticate(ctx, token)
	if err != nil {
		t.Fatalf("a token within its lifetime: %v", err)
	}
	secret, _, err := store.CreateTokenSession(ctx, auth.ID, "UA", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RegenerateToken(ctx, "regenerated", Maker{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("regenerate a missing token: %v", err)
	}
	if _, err := store.CreateExpiringToken(ctx, "regenerated", RoleOperator, time.Minute); err != nil {
		t.Fatal(err)
	}
	regenerated, err := store.RegenerateToken(ctx, "regenerated", Maker{})
	if err != nil {
		t.Fatal(err)
	}

	*now = now.Add(time.Minute)
	if _, err := store.Authenticate(ctx, regenerated); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a regenerated token outlived the expiry of the one it replaced: %v", err)
	}
	if _, err := store.Authenticate(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an expired token authenticated: %v", err)
	}
	if _, err := store.AuthenticateSession(ctx, secret); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a session of an expired token authenticated: %v", err)
	}
	lasting, err := store.CreateToken(ctx, "lasting", RoleOperator)
	if err != nil {
		t.Fatal(err)
	}

	if err := store.PruneExpiredAuth(ctx); err != nil {
		t.Fatal(err)
	}
	var tokens, sessions int
	_ = store.q().QueryRowContext(ctx, `SELECT COUNT(*) FROM tokens`).Scan(&tokens)
	_ = store.q().QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions`).Scan(&sessions)
	if tokens != 1 || sessions != 0 {
		t.Fatalf("after prune: tokens = %d, sessions = %d, want 1, 0", tokens, sessions)
	}
	if _, err := store.Authenticate(ctx, lasting); err != nil {
		t.Fatalf("a token with no expiry: %v", err)
	}
}

func TestTokensAuthenticateByHashOnly(t *testing.T) {
	store := openStore(t)
	token, err := store.CreateToken(t.Context(), "runner-1", RoleRunner)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, TokenPrefix) || len(token) != len(TokenPrefix)+64 {
		t.Fatalf("token = %q", token)
	}
	if auth, err := store.Authenticate(t.Context(), token); err != nil || auth.Name != "runner-1" || auth.Role != RoleRunner {
		t.Fatalf("name = %q, err = %v", auth.Name, err)
	}
	if _, err := store.Authenticate(t.Context(), "wrong"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong token: %v", err)
	}
	var stored, prefix string
	if err := store.q().QueryRowContext(t.Context(), `SELECT token_hash, prefix FROM tokens`).Scan(&stored, &prefix); err != nil || stored == token || prefix != token[:tokenPrefixDisplayLength] {
		t.Fatalf("stored = %q, prefix = %q, err = %v", stored, prefix, err)
	}
	if _, err := store.CreateToken(t.Context(), " ", RoleRunner); err == nil {
		t.Fatal("empty name accepted")
	}
	if _, err := store.CreateToken(t.Context(), "bad/name", RoleOperator); err == nil {
		t.Fatal("slash in name accepted")
	}
}

func TestATokenWorksWithoutAPrefixAndRegenerateKeepsNameAndRole(t *testing.T) {
	store, runners := openStoreWithRunners(t)
	legacy := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if _, err := store.q().ExecContext(t.Context(), `INSERT INTO tokens(id,name,token_hash,created_at,role) VALUES('old1','legacy',?,?,?)`, hashToken(legacy), database.Stamp(time.Now().UTC()), RoleOperator); err != nil {
		t.Fatal(err)
	}
	if auth, err := store.Authenticate(t.Context(), legacy); err != nil || auth.Name != "legacy" || auth.Role != RoleOperator {
		t.Fatalf("legacy auth = (%q, %q, %v)", auth.Name, auth.Role, err)
	}
	tokens, err := store.ListTokens(t.Context())
	if err != nil || len(tokens) != 1 || tokens[0].Prefix != "" {
		t.Fatalf("tokens = %+v, err = %v", tokens, err)
	}

	fresh, err := store.RegenerateToken(t.Context(), "legacy", Maker{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(fresh, TokenPrefix) || fresh == legacy {
		t.Fatalf("fresh = %q", fresh)
	}
	if _, err := store.Authenticate(t.Context(), legacy); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old legacy token still works: %v", err)
	}
	if auth, err := store.Authenticate(t.Context(), fresh); err != nil || auth.Name != "legacy" || auth.Role != RoleOperator {
		t.Fatalf("fresh auth = (%q, %q, %v)", auth.Name, auth.Role, err)
	}

	oldRunner, err := store.CreateToken(t.Context(), "vm-1", RoleRunner)
	if err != nil {
		t.Fatal(err)
	}
	newRunner, err := store.RegenerateToken(t.Context(), "vm-1", Maker{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Authenticate(t.Context(), oldRunner); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old runner token still works: %v", err)
	}
	if auth, err := store.Authenticate(t.Context(), newRunner); err != nil || auth.Name != "vm-1" || auth.Role != RoleRunner {
		t.Fatalf("new runner auth = (%q, %q, %v)", auth.Name, auth.Role, err)
	}
	if !slices.Equal(runners.forgotten, []string{"legacy", "vm-1"}) {
		t.Fatalf("runners forgotten after regenerates = %v, want [legacy vm-1]", runners.forgotten)
	}

	if _, err := store.RegenerateToken(t.Context(), "missing", Maker{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing regenerate = %v", err)
	}
	if err := store.RevokeToken(t.Context(), "vm-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RegenerateToken(t.Context(), "vm-1", Maker{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked regenerate = %v", err)
	}
	if !slices.Equal(runners.forgotten, []string{"legacy", "vm-1", "vm-1"}) {
		t.Fatalf("runners forgotten = %v, want the two regenerates and the revoke, and nothing for the missing token", runners.forgotten)
	}
}

func TestATokenNameIsNeverReused(t *testing.T) {
	store := openStore(t)
	token, err := store.CreateToken(t.Context(), "alice", RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateToken(t.Context(), "alice", RoleOperator); !errors.Is(err, ErrTokenExists) {
		t.Fatalf("error = %v", err)
	}
	if err := store.RevokeToken(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Authenticate(t.Context(), token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v", err)
	}
	if err := store.RevokeToken(t.Context(), "alice"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v", err)
	}
	if _, err := store.CreateToken(t.Context(), "alice", RoleOperator); !errors.Is(err, ErrTokenNameUsed) {
		t.Fatalf("a new token took a revoked token's name: error = %v", err)
	}
	if _, err := store.CreateToken(t.Context(), "alice-2", RoleOperator); err != nil {
		t.Fatal(err)
	}
	tokens, err := store.ListTokens(t.Context())
	if err != nil || len(tokens) != 2 || tokens[0].RevokedAt == nil || tokens[1].Name != "alice-2" {
		t.Fatalf("tokens = %+v, err = %v", tokens, err)
	}
}

func TestTokenUseIsRecordedAtMostOncePerMinute(t *testing.T) {
	store := openStore(t)
	if store.db.Engine() == database.Postgres {
		t.Skip("SQLite trigger syntax test")
	}
	token, err := store.CreateToken(t.Context(), "runner-1", RoleRunner)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE token_writes (at TEXT)`,
		`CREATE TRIGGER count_token_writes AFTER UPDATE OF last_used_at ON tokens BEGIN INSERT INTO token_writes VALUES (NEW.last_used_at); END`,
	} {
		if _, err := store.q().ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	writes := func() int {
		t.Helper()
		var count int
		if err := store.q().QueryRowContext(t.Context(), `SELECT count(*) FROM token_writes`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	start := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	for _, step := range []struct {
		at     time.Duration
		writes int
	}{
		{0, 1},
		{30 * time.Second, 1},
		{59 * time.Second, 1},
		{61 * time.Second, 2},
		{90 * time.Second, 2},
		{122 * time.Second, 3},
	} {
		now := start.Add(step.at)
		store.SetClock(func() time.Time { return now })
		if auth, err := store.Authenticate(t.Context(), token); err != nil || auth.Name != "runner-1" || auth.Role != RoleRunner {
			t.Fatalf("at %v: name = %q, role = %q, err = %v", step.at, auth.Name, auth.Role, err)
		}
		if got := writes(); got != step.writes {
			t.Fatalf("at %v: writes = %d, want %d", step.at, got, step.writes)
		}
	}
	tokens, err := store.ListTokens(t.Context())
	if err != nil || len(tokens) != 1 || tokens[0].LastUsedAt == nil || !tokens[0].LastUsedAt.Equal(start.Add(122*time.Second)) {
		t.Fatalf("tokens = %+v, err = %v", tokens, err)
	}
}

func TestTokenScopesAndRevocation(t *testing.T) {
	store := openStore(t)
	readToken, err := store.CreateScopedToken(t.Context(), "watcher", RoleOperator, ScopeRead, Maker{})
	if err != nil {
		t.Fatal(err)
	}
	runToken, err := store.CreateScopedToken(t.Context(), "grokbot", RoleOperator, ScopeRun, Maker{})
	if err != nil {
		t.Fatal(err)
	}
	fullToken, err := store.CreateToken(t.Context(), "alice", RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	runnerToken, err := store.CreateToken(t.Context(), "vm-1", RoleRunner)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.CreateScopedToken(t.Context(), "bad1", RoleOperator, "admin", Maker{}); err == nil {
		t.Fatal("unknown scope accepted")
	}
	if _, err := store.CreateScopedToken(t.Context(), "bad2", RoleRunner, ScopeRead, Maker{}); err == nil {
		t.Fatal("runner token with scope accepted")
	}

	if auth, err := store.Authenticate(t.Context(), readToken); err != nil || auth.Name != "watcher" || auth.Role != RoleOperator || auth.Scope != ScopeRead {
		t.Fatalf("read auth = %+v, err = %v", auth, err)
	}
	if auth, err := store.Authenticate(t.Context(), runToken); err != nil || auth.Name != "grokbot" || auth.Role != RoleOperator || auth.Scope != ScopeRun {
		t.Fatalf("run auth = %+v, err = %v", auth, err)
	}
	if auth, err := store.Authenticate(t.Context(), fullToken); err != nil || auth.Name != "alice" || auth.Role != RoleOperator || auth.Scope != ScopeAll {
		t.Fatalf("full auth = %+v, err = %v", auth, err)
	}
	if auth, err := store.Authenticate(t.Context(), runnerToken); err != nil || auth.Name != "vm-1" || auth.Role != RoleRunner || auth.Scope != ScopeAll {
		t.Fatalf("runner auth = %+v, err = %v", auth, err)
	}

	for _, tc := range []struct {
		role, scope, want string
		ok                bool
	}{
		{RoleOperator, ScopeAll, ScopeRead, true},
		{RoleOperator, ScopeAll, ScopeRun, true},
		{RoleOperator, ScopeAll, ScopeAll, true},
		{RoleOperator, ScopeRun, ScopeRead, true},
		{RoleOperator, ScopeRun, ScopeRun, true},
		{RoleOperator, ScopeRun, ScopeAll, false},
		{RoleOperator, ScopeRead, ScopeRead, true},
		{RoleOperator, ScopeRead, ScopeRun, false},
		{RoleOperator, ScopeRead, ScopeAll, false},
		{RoleRunner, ScopeAll, ScopeRead, false},
		{RoleRunner, ScopeAll, ScopeRun, false},
		{RoleRunner, ScopeAll, ScopeAll, false},
	} {
		if got := AllowsScope(tc.role, tc.scope, tc.want); got != tc.ok {
			t.Fatalf("AllowsScope(%q, %q, %q) = %v, want %v", tc.role, tc.scope, tc.want, got, tc.ok)
		}
	}

	freshRun, err := store.RegenerateToken(t.Context(), "grokbot", Maker{})
	if err != nil {
		t.Fatal(err)
	}
	if auth, err := store.Authenticate(t.Context(), freshRun); err != nil || auth.Name != "grokbot" || auth.Scope != ScopeRun {
		t.Fatalf("regenerated auth = %+v, err = %v", auth, err)
	}

	if err := store.RevokeToken(t.Context(), "grokbot"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Authenticate(t.Context(), freshRun); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked token auth = %v", err)
	}
	if _, err := store.Authenticate(t.Context(), readToken); err != nil {
		t.Fatalf("other token failed after revoking grokbot: %v", err)
	}

	listed, err := store.ListTokens(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	scopes := map[string]string{}
	for _, info := range listed {
		if info.RevokedAt == nil {
			scopes[info.Name] = info.Scope
		}
	}
	if scopes["watcher"] != ScopeRead || scopes["alice"] != ScopeAll {
		t.Fatalf("active scopes = %+v", scopes)
	}
}

func TestDeleteToken(t *testing.T) {
	store := openStore(t)

	ctx := t.Context()

	raw, err := store.CreateToken(ctx, "reload-temp", RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Authenticate(ctx, raw); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteToken(ctx, "reload-temp"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Authenticate(ctx, raw); err == nil {
		t.Fatal("deleted token still authenticates")
	}
	listed, err := store.ListTokens(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 0 {
		t.Fatalf("ListTokens = %+v, want empty", listed)
	}
}

func TestATokenStaysValidWhenItsRunnerCannotBeForgotten(t *testing.T) {
	store, runners := openStoreWithRunners(t)
	token, err := store.CreateToken(t.Context(), "vm-1", RoleRunner)
	if err != nil {
		t.Fatal(err)
	}
	runners.err = errors.New("fleet unavailable")

	if err := store.RevokeToken(t.Context(), "vm-1"); !errors.Is(err, runners.err) {
		t.Fatalf("revoke err = %v, want %v", err, runners.err)
	}
	if _, _, err := store.RegenerateTokenWithID(t.Context(), "vm-1", Maker{}); !errors.Is(err, runners.err) {
		t.Fatalf("regenerate err = %v, want %v", err, runners.err)
	}
	if _, err := store.Authenticate(t.Context(), token); err != nil {
		t.Fatalf("token after failed revoke and regenerate: %v", err)
	}
}

func TestDisablingAUserRevokesTheTokensTheyOwn(t *testing.T) {
	store, runners := openStoreWithRunners(t)
	ctx := t.Context()
	boss, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "1", Login: "boss"}, "github-id:1", "")
	if err != nil {
		t.Fatal(err)
	}
	invite, _, err := store.CreateInvite(ctx, UserRoleAdmin, GitHubAccount{ID: "2", Login: "dev"}, "", boss.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	dev, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "2", Login: "dev"}, "github-id:1", invite.ID)
	if err != nil {
		t.Fatal(err)
	}
	create := func(name, role string, maker Maker) (secret, id string) {
		t.Helper()
		secret, err := store.CreateScopedToken(ctx, name, role, ScopeAll, maker)
		if err != nil {
			t.Fatal(err)
		}
		auth, err := store.Authenticate(ctx, secret)
		if err != nil {
			t.Fatal(err)
		}
		return secret, auth.ID
	}
	laptop, laptopID := create("laptop", RoleOperator, Maker{UserID: dev.User.ID})
	runner, _ := create("dev-runner", RoleRunner, Maker{TokenID: laptopID})
	bosses, _ := create("boss-laptop", RoleOperator, Maker{UserID: boss.User.ID})
	host, _ := create("host", RoleOperator, Maker{})

	disabled := true
	if _, err := store.UpdateUser(ctx, dev.User.ID, nil, &disabled); err != nil {
		t.Fatal(err)
	}
	for name, secret := range map[string]string{"laptop": laptop, "dev-runner": runner} {
		if _, err := store.Authenticate(ctx, secret); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s after its owner was disabled: err = %v", name, err)
		}
	}
	for name, secret := range map[string]string{"boss-laptop": bosses, "host": host} {
		if _, err := store.Authenticate(ctx, secret); err != nil {
			t.Errorf("%s after someone else was disabled: %v", name, err)
		}
	}
	slices.Sort(runners.forgotten)
	if !slices.Equal(runners.forgotten, []string{"dev-runner", "laptop"}) {
		t.Errorf("forgotten runners = %v", runners.forgotten)
	}
	if _, err := store.CreateScopedToken(ctx, "again", RoleOperator, ScopeAll, Maker{UserID: dev.User.ID}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a disabled user made a token: err = %v", err)
	}
}

func TestDemotingAUserRevokesTheTokensTheirRoleCannotHold(t *testing.T) {
	store, _ := openStoreWithRunners(t)
	ctx := t.Context()
	boss, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "1", Login: "boss"}, "github-id:1", "")
	if err != nil {
		t.Fatal(err)
	}
	invite, _, err := store.CreateInvite(ctx, UserRoleAdmin, GitHubAccount{ID: "2", Login: "dev"}, "", boss.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	dev, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "2", Login: "dev"}, "github-id:1", invite.ID)
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{}
	for _, token := range []struct{ name, role, scope string }{
		{"full", RoleOperator, ScopeAll},
		{"run", RoleOperator, ScopeRun},
		{"read", RoleOperator, ScopeRead},
		{"dev-runner", RoleRunner, ScopeAll},
	} {
		secret, err := store.CreateScopedToken(ctx, token.name, token.role, token.scope, Maker{UserID: dev.User.ID})
		if err != nil {
			t.Fatal(err)
		}
		secrets[token.name] = secret
	}
	if secrets["helper"], err = store.CreateForgeToken(ctx, "helper", []string{"owner/repo"}, dev.User.ID); err != nil {
		t.Fatal(err)
	}
	valid := func() []string {
		var names []string
		for name, secret := range secrets {
			if _, err := store.Authenticate(ctx, secret); err == nil {
				names = append(names, name)
			} else if !errors.Is(err, ErrNotFound) {
				t.Fatal(err)
			}
		}
		slices.Sort(names)
		return names
	}
	demote := func(role string) {
		t.Helper()
		if _, err := store.UpdateUser(ctx, dev.User.ID, &role, nil); err != nil {
			t.Fatal(err)
		}
	}

	demote(UserRoleMember)
	if got := valid(); !slices.Equal(got, []string{"helper", "read", "run"}) {
		t.Errorf("tokens a member keeps = %v, want [helper read run]", got)
	}
	demote(UserRoleViewer)
	if got := valid(); !slices.Equal(got, []string{"helper", "read"}) {
		t.Errorf("tokens a viewer keeps = %v, want [helper read]", got)
	}
	disabled := true
	if _, err := store.UpdateUser(ctx, dev.User.ID, nil, &disabled); err != nil {
		t.Fatal(err)
	}
	if got := valid(); len(got) != 0 {
		t.Errorf("tokens a disabled member keeps = %v, want none", got)
	}
}

func TestRegeneratingATokenGivesItToWhoeverRegeneratedIt(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	boss, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "1", Login: "boss"}, "github-id:1", "")
	if err != nil {
		t.Fatal(err)
	}
	invite, _, err := store.CreateInvite(ctx, UserRoleAdmin, GitHubAccount{ID: "2", Login: "dev"}, "", boss.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	dev, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "2", Login: "dev"}, "github-id:1", invite.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateScopedToken(ctx, "ci", RoleOperator, ScopeAll, Maker{UserID: boss.User.ID}); err != nil {
		t.Fatal(err)
	}
	regenerated, err := store.RegenerateToken(ctx, "ci", Maker{UserID: dev.User.ID})
	if err != nil {
		t.Fatal(err)
	}
	disabled := true
	if _, err := store.UpdateUser(ctx, dev.User.ID, nil, &disabled); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Authenticate(ctx, regenerated); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a token after the user who regenerated it was disabled: err = %v", err)
	}
}

func TestAForgeTokenHasAnOwnerAndDoesNothingElse(t *testing.T) {
	store, _ := openStoreWithRunners(t)
	ctx := t.Context()
	boss, err := store.ResolveGitHubLogin(ctx, GitHubProfile{ID: "1", Login: "boss"}, "github-id:1", "")
	if err != nil {
		t.Fatal(err)
	}
	owner := boss.User.ID
	secret, err := store.CreateForgeToken(ctx, "helper", []string{"owner/repo", "git.example.com/owner/other"}, owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RegenerateToken(ctx, "helper", Maker{UserID: owner}); !errors.Is(err, ErrForgeTokenKept) {
		t.Errorf("regenerate: err = %v", err)
	}
	auth, err := store.Authenticate(ctx, secret)
	if err != nil || auth.Role != RoleForge || !slices.Equal(auth.ForgeRead, []string{"owner/repo", "git.example.com/owner/other"}) {
		t.Fatalf("auth = %+v, err = %v", auth, err)
	}
	if got, err := store.ActsFor(ctx, Maker{TokenID: auth.ID}); err != nil || got != owner {
		t.Errorf("acts for %q, err = %v; want %q", got, err, owner)
	}
	for _, scope := range []string{ScopeRead, ScopeRun, ScopeAll} {
		if AllowsScope(auth.Role, auth.Scope, scope) {
			t.Errorf("a forge token has the scope %q", scope)
		}
	}
	if Allows(auth.Role, RoleRunner) || Allows(RoleOperator, RoleForge) {
		t.Error("the role forge mixes with another role")
	}
	for name, make := range map[string]func() error{
		"no repository": func() error { _, err := store.CreateForgeToken(ctx, "bad", nil, owner); return err },
		"a space": func() error {
			_, err := store.CreateForgeToken(ctx, "bad", []string{"owner/a owner/b"}, owner)
			return err
		},
		"no owner": func() error { _, err := store.CreateForgeToken(ctx, "bad", []string{"owner/repo"}, ""); return err },
		"a stranger": func() error {
			_, err := store.CreateForgeToken(ctx, "bad", []string{"owner/repo"}, "u_none")
			return err
		},
		"a plain token": func() error { _, err := store.CreateToken(ctx, "bad", RoleForge); return err },
	} {
		if err := make(); err == nil {
			t.Errorf("%s: made a forge token", name)
		}
	}
}

func TestNobodyMakesATokenWithoutAKnownRole(t *testing.T) {
	store := openStore(t)
	for _, role := range []string{"", "captain"} {
		if _, err := store.CreateToken(t.Context(), "plain", role); err == nil {
			t.Errorf("made a token with the role %q", role)
		}
		if _, err := store.CreateExpiringToken(t.Context(), "expiring", role, time.Minute); err == nil {
			t.Errorf("made an expiring token with the role %q", role)
		}
	}
	if tokens, err := store.ListTokens(t.Context()); err != nil || len(tokens) != 0 {
		t.Errorf("tokens = %+v, err = %v, want none", tokens, err)
	}
}

func TestAnUnknownTokenRoleAllowsNothing(t *testing.T) {
	for _, role := range []string{"", "captain"} {
		for _, want := range []string{RoleOperator, RoleRunner, RoleForge} {
			if Allows(role, want) {
				t.Errorf("the role %q acts as %s", role, want)
			}
		}
		for _, scope := range []string{ScopeRead, ScopeRun, ScopeAll} {
			if AllowsScope(role, ScopeAll, scope) {
				t.Errorf("the role %q has the scope %q", role, scope)
			}
		}
	}
}

func TestANumberedTokenTakesTheFirstFreeName(t *testing.T) {
	store, _ := openAuthTestStore(t)
	secrets := map[string]bool{}
	for _, want := range []string{"local-commands-web", "local-commands-web-2", "local-commands-web-3"} {
		name, secret, err := store.CreateNumberedToken(t.Context(), "local-commands-web", RoleOperator)
		if err != nil || name != want || secret == "" || secrets[secret] {
			t.Fatalf("name = %q, err = %v; want the name %q and a secret of its own", name, err, want)
		}
		secrets[secret] = true
		if name == "local-commands-web-2" {
			if err := store.RevokeToken(t.Context(), name); err != nil {
				t.Fatal(err)
			}
		}
	}
	if name, secret, err := store.CreateNumberedToken(t.Context(), "a/b", RoleOperator); err == nil {
		t.Errorf("name = %q, secret = %t, err = nil; want the refusal of a name that no token can have", name, secret != "")
	}
}
