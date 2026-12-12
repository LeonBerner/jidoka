package controlplane

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func (of *oauthFixture) createUserWithSession(t *testing.T, ghID int64, login, email, role string) (identity.User, *http.Cookie) {
	t.Helper()
	_, secret, err := of.identity.CreateInvite(t.Context(), role, identity.GitHubAccount{ID: strconv.FormatInt(ghID, 10), Login: login}, "", "cli")
	if err != nil {
		t.Fatal(err)
	}
	of.gh.setIdentity(ghID, login, strings.ToUpper(login[:1])+login[1:], "https://avatars.githubusercontent.com/u/1", []map[string]any{
		{"email": email, "primary": true, "verified": true},
	})
	resp, cookie := of.doOAuthLogin(t, "/", of.prepareInvite(t, secret))
	if resp.StatusCode != http.StatusFound || cookie == nil {
		t.Fatalf("login for %s failed: status=%d loc=%q", login, resp.StatusCode, resp.Header.Get("Location"))
	}
	user, err := of.identity.FindUserByIDOrLogin(t.Context(), login)
	if err != nil {
		t.Fatal(err)
	}
	return user, cookie
}

func (of *oauthFixture) doReq(method, path string, cookie *http.Cookie, bearer string, body any) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Host = "jidoka.example.com"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	of.h.ServeHTTP(rec, req)
	return rec
}

func TestRBACMatrixAcrossAllRolesAndPlanes(t *testing.T) {
	of := newOAuthFixture(t, "github-id:1")
	if err := of.server.factoryStore.AddProject(t.Context(), "owner/repo", "boss"); err != nil {
		t.Fatal(err)
	}

	// Bootstrap admin, invite member & viewer, create typed runner + scoped operator tokens.
	of.gh.setIdentity(1, "boss", "Boss", "https://avatars.githubusercontent.com/u/1", []map[string]any{{"email": "boss@team.example", "primary": true, "verified": true}})
	_, adminCookie := of.doOAuthLogin(t, "/", nil)
	_, memberCookie := of.createUserWithSession(t, 2, "dev", "dev@team.example", identity.UserRoleMember)
	_, viewerCookie := of.createUserWithSession(t, 3, "obs", "obs@team.example", identity.UserRoleViewer)

	runnerTok, err := of.identity.CreateToken(t.Context(), "vm-runner", identity.RoleRunner)
	if err != nil {
		t.Fatal(err)
	}
	readTok, err := of.identity.CreateScopedToken(t.Context(), "ci-read", identity.RoleOperator, identity.ScopeRead, identity.Maker{})
	if err != nil {
		t.Fatal(err)
	}
	runTok, err := of.identity.CreateScopedToken(t.Context(), "ci-run", identity.RoleOperator, identity.ScopeRun, identity.Maker{})
	if err != nil {
		t.Fatal(err)
	}

	type expectation struct {
		name   string
		method string
		path   string
		body   any
		unauth int
		viewer int
		member int
		admin  int
		runner int
	}

	matrix := []expectation{
		{"GetMe", http.MethodPost, "/api/jidoka.v1.IdentityService/GetMe", map[string]any{}, 401, 200, 200, 200, 403},
		{"ListJobs", http.MethodPost, "/api/jidoka.v1.JobService/ListJobs", map[string]any{}, 401, 200, 200, 200, 403},
		{"ListRunners", http.MethodGet, "/api/jidoka.v1.RunnerService/ListRunners?encoding=json&message=%7B%7D", nil, 401, 200, 200, 200, 403},
		{"ListRepositories", http.MethodPost, "/api/jidoka.v1.SetupService/ListRepositories", map[string]any{}, 401, 200, 200, 200, 403},
		{"ListPipelines", http.MethodPost, "/api/jidoka.v1.PipelineService/ListPipelines", map[string]any{}, 401, 200, 200, 200, 403},
		{"ListAgents", http.MethodPost, "/api/jidoka.v1.AgentService/ListAgents", map[string]any{}, 401, 200, 200, 200, 403},
		{"ListAutomations", http.MethodPost, "/api/jidoka.v1.AutomationService/ListAutomations", map[string]any{}, 401, 200, 200, 200, 403},
		{"CreateAutomation", http.MethodPost, "/api/jidoka.v1.AutomationService/CreateAutomation", map[string]any{}, 401, 403, 400, 400, 403},
		{"UpdateAutomation", http.MethodPost, "/api/jidoka.v1.AutomationService/UpdateAutomation", map[string]any{}, 401, 403, 400, 400, 403},
		{"DeleteAutomation", http.MethodPost, "/api/jidoka.v1.AutomationService/DeleteAutomation", map[string]string{"name": "missing"}, 401, 403, 404, 404, 403},
		{"RunAutomation", http.MethodPost, "/api/jidoka.v1.AutomationService/RunAutomation", map[string]string{"name": "missing"}, 401, 403, 404, 404, 403},
		{"Reload", http.MethodPost, "/api/jidoka.v1.PipelineService/Reload", map[string]any{}, 401, 403, 403, 400, 403},
		{"GetLedger", http.MethodPost, "/api/jidoka.v1.InsightsService/GetLedger", map[string]any{}, 401, 200, 200, 200, 403},
		{"GetUsage", http.MethodPost, "/api/jidoka.v1.InsightsService/GetUsage", map[string]any{}, 401, 200, 200, 200, 403},
		{"GetStats", http.MethodPost, "/api/jidoka.v1.InsightsService/GetStats", map[string]any{}, 401, 200, 200, 200, 403},
		{"GetJob", http.MethodPost, "/api/jidoka.v1.JobService/GetJob", map[string]string{"jobId": "j_missing"}, 401, 404, 404, 404, 403},
		{"CreateJob", http.MethodPost, "/api/jidoka.v1.JobService/CreateJob", map[string]any{"key": "k1", "pipeline": "default", "repository": "owner/repo", "prompt": "hi"}, 401, 403, 200, 200, 403},
		{"CancelJob", http.MethodPost, "/api/jidoka.v1.JobService/CancelJob", map[string]string{"jobId": "j_missing"}, 401, 403, 404, 404, 403},
		{"RerunJob", http.MethodPost, "/api/jidoka.v1.JobService/RerunJob", map[string]string{"jobId": "j_missing"}, 401, 403, 404, 404, 403},
		{"ReplyJob", http.MethodPost, "/api/jidoka.v1.JobService/ReplyJob", map[string]string{"jobId": "j_missing", "message": "Hello"}, 401, 403, 404, 404, 403},
		{"ApproveGate", http.MethodPost, "/api/jidoka.v1.JobService/ApproveGate", map[string]string{"jobId": "j_missing"}, 401, 403, 404, 404, 403},
		{"DenyGate", http.MethodPost, "/api/jidoka.v1.JobService/DenyGate", map[string]string{"jobId": "j_missing"}, 401, 403, 404, 404, 403},
		{"ListRunEvents", http.MethodPost, "/api/jidoka.v1.RunService/ListRunEvents", map[string]string{"runId": "run_missing"}, 401, 404, 404, 404, 403},
		{"GetRunOutput", http.MethodPost, "/api/jidoka.v1.RunService/GetRunOutput", map[string]string{"runId": "run_missing"}, 401, 404, 404, 404, 403},
		{"GetRunPatch", http.MethodPost, "/api/jidoka.v1.RunService/GetRunPatch", map[string]string{"runId": "run_missing"}, 401, 404, 404, 404, 403},
		{"GetSetup", http.MethodPost, "/api/jidoka.v1.SetupService/GetSetup", map[string]any{}, 401, 403, 403, 200, 403},
		{"GetGitHubSettings", http.MethodPost, "/api/jidoka.v1.SetupService/GetGitHubSettings", map[string]any{}, 401, 403, 403, 200, 403},
		{"GetLinearSettings", http.MethodPost, "/api/jidoka.v1.SetupService/GetLinearSettings", map[string]any{}, 401, 403, 403, 200, 403},
		{"ListTokens", http.MethodPost, "/api/jidoka.v1.TokenService/ListTokens", map[string]any{}, 401, 403, 403, 200, 403},
		{"CreateToken", http.MethodPost, "/api/jidoka.v1.TokenService/CreateToken", map[string]any{}, 401, 403, 403, 400, 403},
		{"RegenerateToken", http.MethodPost, "/api/jidoka.v1.TokenService/RegenerateToken", map[string]string{"name": "missing"}, 401, 403, 403, 404, 403},
		{"RevokeToken", http.MethodPost, "/api/jidoka.v1.TokenService/RevokeToken", map[string]string{"name": "missing"}, 401, 403, 403, 404, 403},
		{"ListMembers", http.MethodPost, "/api/jidoka.v1.TeamService/ListMembers", map[string]any{}, 401, 403, 403, 200, 403},
		{"UpdateMember", http.MethodPost, "/api/jidoka.v1.TeamService/UpdateMember", map[string]any{}, 401, 403, 403, 400, 403},
		{"ListInvites", http.MethodPost, "/api/jidoka.v1.TeamService/ListInvites", map[string]any{}, 401, 403, 403, 200, 403},
		{"CreateInvite", http.MethodPost, "/api/jidoka.v1.TeamService/CreateInvite", map[string]any{}, 401, 403, 403, 400, 403},
		{"RegenerateInvite", http.MethodPost, "/api/jidoka.v1.TeamService/RegenerateInvite", map[string]string{"id": "missing"}, 401, 403, 403, 404, 403},
		{"RevokeInvite", http.MethodPost, "/api/jidoka.v1.TeamService/RevokeInvite", map[string]string{"id": "missing"}, 401, 403, 403, 404, 403},
		{"LinkForgeAccount", http.MethodPost, "/api/jidoka.v1.TeamService/LinkForgeAccount", map[string]any{}, 401, 403, 403, 400, 403},
		{"UnlinkForgeAccount", http.MethodPost, "/api/jidoka.v1.TeamService/UnlinkForgeAccount", map[string]any{}, 401, 403, 403, 404, 403},
		{"AddProject", http.MethodPost, "/api/jidoka.v1.SetupService/AddProject", map[string]any{}, 401, 403, 403, 400, 403},
		{"RemoveProject", http.MethodPost, "/api/jidoka.v1.SetupService/RemoveProject", map[string]string{"repository": "owner/missing"}, 401, 403, 403, 404, 403},
		{"SetProjectCap", http.MethodPost, "/api/jidoka.v1.SetupService/SetProjectCap", map[string]string{"repository": "owner/missing"}, 401, 403, 403, 404, 403},
		{"ListMySessions", http.MethodPost, "/api/jidoka.v1.IdentityService/ListMySessions", map[string]any{}, 401, 200, 200, 200, 403},
		{"RevokeMySession", http.MethodPost, "/api/jidoka.v1.IdentityService/RevokeMySession", map[string]string{"id": "missing"}, 401, 404, 404, 404, 403},
		// The public methods answer the same to every caller. Token sign-in is off
		// on an instance that signs in with GitHub.
		{"GetAuthStatus", http.MethodPost, "/api/jidoka.v1.IdentityService/GetAuthStatus", map[string]any{}, 200, 200, 200, 200, 200},
		{"SignIn", http.MethodPost, "/api/jidoka.v1.IdentityService/SignIn", map[string]string{"token": "wrong"}, 403, 403, 403, 403, 403},
		{"PrepareInvite", http.MethodPost, "/api/jidoka.v1.IdentityService/PrepareInvite", map[string]string{"token": "wrong"}, 404, 404, 404, 404, 404},
		{"RemoveRunner", http.MethodPost, "/api/jidoka.v1.RunnerService/RemoveRunner", map[string]string{"name": "missing"}, 401, 403, 403, 404, 403},
		{"DeleteJob", http.MethodPost, "/api/jidoka.v1.JobService/DeleteJob", map[string]string{"jobId": "j_missing"}, 401, 403, 403, 404, 403},
		{"Exchange", http.MethodPost, exchangePath, map[string]any{}, 401, 401, 401, 401, 200},
	}

	// Every method of the services that stand for who is calling is in the
	// matrix, so a method added to the contract is tested for each role. SignOut
	// ends the session a row's cookie holds, so it is tested at the end.
	covered := map[string]bool{"jidoka.v1.IdentityService.SignOut": true}
	for _, tc := range matrix {
		covered[strings.ReplaceAll(strings.TrimPrefix(tc.path, "/api/"), "/", ".")] = true
	}
	for _, method := range contractMethods(identityServices...) {
		if !covered[string(method.FullName())] {
			t.Errorf("%s is not in the RBAC matrix", method.FullName())
		}
	}

	for _, tc := range matrix {
		t.Run(tc.name, func(t *testing.T) {
			if got := of.doReq(tc.method, tc.path, nil, "", tc.body).Code; got != tc.unauth {
				t.Errorf("unauth = %d, want %d", got, tc.unauth)
			}
			if got := of.doReq(tc.method, tc.path, viewerCookie, "", tc.body).Code; got != tc.viewer {
				t.Errorf("viewer = %d, want %d", got, tc.viewer)
			}
			if got := of.doReq(tc.method, tc.path, memberCookie, "", tc.body).Code; got != tc.member {
				t.Errorf("member = %d, want %d", got, tc.member)
			}
			if got := of.doReq(tc.method, tc.path, adminCookie, "", tc.body).Code; got != tc.admin {
				t.Errorf("admin = %d, want %d", got, tc.admin)
			}
			if got := of.doReq(tc.method, tc.path, nil, runnerTok, tc.body).Code; got != tc.runner {
				t.Errorf("runner = %d, want %d", got, tc.runner)
			}
		})
	}

	// MCP: cookie ignored (401); read-scoped bearer calling create_job returns HTTP 200 + JSON-RPC isError: true; run-scoped succeeds.
	mcpCall := map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "create_job", "arguments": map[string]any{"key": "mcp-rbac", "repository": "owner/repo", "prompt": "do it"}},
	}
	if rec := of.doReq(http.MethodPost, "/mcp", adminCookie, "", mcpCall); rec.Code != http.StatusUnauthorized {
		t.Fatalf("MCP with cookie = %d, want 401", rec.Code)
	}
	rec := of.doReq(http.MethodPost, "/mcp", nil, readTok, mcpCall)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"isError":true`) {
		t.Fatalf("MCP read token on create_job = %d: %s", rec.Code, rec.Body.String())
	}
	rec = of.doReq(http.MethodPost, "/mcp", nil, runTok, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "ping"})
	if rec.Code != http.StatusOK {
		t.Fatalf("MCP run token ping = %d: %s", rec.Code, rec.Body.String())
	}

	// A viewer can sign out, and the cookie it signed out with is cleared.
	rec = of.doReq(http.MethodPost, "/api/jidoka.v1.IdentityService/SignOut", viewerCookie, "", map[string]any{})
	if cleared := findCookie(rec.Result()); rec.Code != http.StatusOK || cleared == nil || cleared.MaxAge >= 0 {
		t.Fatalf("viewer SignOut = %d, cookie = %+v, want 200 and a cleared cookie", rec.Code, cleared)
	}
	if rec := of.doReq(http.MethodPost, "/api/jidoka.v1.IdentityService/GetMe", viewerCookie, "", map[string]any{}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("a signed out viewer's GetMe = %d, want 401", rec.Code)
	}
}

// decodeCall reads a Connect JSON response into a message.
func decodeCall(t *testing.T, rec *httptest.ResponseRecorder, message proto.Message) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if err := protojson.Unmarshal(rec.Body.Bytes(), message); err != nil {
		t.Fatalf("%v: %s", err, rec.Body.String())
	}
}

// The last active admin cannot be demoted or disabled, so a team cannot lock
// itself out.
func TestTheSoleAdminCannotBeDemotedOrDisabled(t *testing.T) {
	of := newOAuthFixture(t, "github-id:1")
	of.gh.setIdentity(1, "boss", "Boss", "https://avatars.githubusercontent.com/u/1", []map[string]any{{"email": "boss@team.example", "primary": true, "verified": true}})
	_, bossCookie := of.doOAuthLogin(t, "/", nil)
	boss, _ := of.identity.FindUserByIDOrLogin(t.Context(), "boss")
	for _, change := range []map[string]any{{"id": boss.ID, "role": "USER_ROLE_MEMBER"}, {"id": boss.ID, "disabled": true}} {
		rec := of.doReq(http.MethodPost, "/api/jidoka.v1.TeamService/UpdateMember", bossCookie, "", change)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"failed_precondition"`) {
			t.Fatalf("change %v to the sole admin = %d: %s", change, rec.Code, rec.Body.String())
		}
	}
}

func TestTeamManagementOffboardingCascadeAndAudit(t *testing.T) {
	of := newOAuthFixture(t, "github-id:1")
	if err := of.server.factoryStore.AddProject(t.Context(), "owner/repo", "boss"); err != nil {
		t.Fatal(err)
	}
	const (
		updateMember     = "/api/jidoka.v1.TeamService/UpdateMember"
		createInvite     = "/api/jidoka.v1.TeamService/CreateInvite"
		prepareInvite    = "/api/jidoka.v1.IdentityService/PrepareInvite"
		regenerateInvite = "/api/jidoka.v1.TeamService/RegenerateInvite"
	)

	of.gh.setIdentity(1, "boss", "Boss", "https://avatars.githubusercontent.com/u/1", []map[string]any{{"email": "boss@team.example", "primary": true, "verified": true}})
	_, bossCookie := of.doOAuthLogin(t, "/", nil)
	boss, _ := of.identity.FindUserByIDOrLogin(t.Context(), "boss")

	// 2. Team invite create / regenerate / revoke + conflict on existing user.
	of.gh.account(2, "dev")
	createRec := of.doReq(http.MethodPost, createInvite, bossCookie, "", map[string]any{"role": "USER_ROLE_MEMBER", "githubLogin": "dev"})
	if createRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("create invite Cache-Control = %q", createRec.Header().Get("Cache-Control"))
	}
	var created jidokav1.CreateInviteResponse
	decodeCall(t, createRec, &created)
	oldSecret := strings.TrimPrefix(created.InviteUrl, "https://jidoka.example.com/#/invite#")
	if !strings.HasPrefix(oldSecret, identity.InvitePrefix) || created.Invite.Role != jidokav1.UserRole_USER_ROLE_MEMBER || created.Invite.GithubLogin != "dev" {
		t.Fatalf("unexpected invite = %v", &created)
	}

	// Regenerating rotates secret (old secret fails PrepareInvite, new secret succeeds).
	regenRec := of.doReq(http.MethodPost, regenerateInvite, bossCookie, "", map[string]any{"id": created.Invite.Id})
	var regened jidokav1.RegenerateInviteResponse
	decodeCall(t, regenRec, &regened)
	newSecret := strings.TrimPrefix(regened.InviteUrl, "https://jidoka.example.com/#/invite#")
	if newSecret == oldSecret {
		t.Fatal("regenerate did not rotate secret")
	}
	if rec := of.doReq(http.MethodPost, prepareInvite, nil, "", map[string]string{"token": oldSecret}); rec.Code != http.StatusNotFound {
		t.Fatalf("old rotated secret = %d, want 404", rec.Code)
	}
	var prepared jidokav1.PrepareInviteResponse
	decodeCall(t, of.doReq(http.MethodPost, prepareInvite, nil, "", map[string]string{"token": newSecret}), &prepared)
	if prepared.Role != jidokav1.UserRole_USER_ROLE_MEMBER || prepared.TargetHint != "github:dev" || prepared.StartUrl != "/auth/github/start" {
		t.Fatalf("prepared = %v", &prepared)
	}

	// List invites never leaks secret or hash.
	listInvRec := of.doReq(http.MethodPost, "/api/jidoka.v1.TeamService/ListInvites", bossCookie, "", map[string]any{})
	var invites jidokav1.ListInvitesResponse
	decodeCall(t, listInvRec, &invites)
	if len(invites.Invites) != 1 || strings.Contains(listInvRec.Body.String(), newSecret) || strings.Contains(listInvRec.Body.String(), "hash") {
		t.Fatalf("list invites leaked a secret or lost the invite: %s", listInvRec.Body.String())
	}

	// Dev accepts invite; immediate role downgrade takes effect on existing session.
	of.gh.setIdentity(2, "dev", "Dev", "https://avatars.githubusercontent.com/u/2", []map[string]any{{"email": "dev@team.example", "primary": true, "verified": true}})
	_, devCookie := of.doOAuthLogin(t, "/", of.prepareInvite(t, newSecret))
	dev, _ := of.identity.FindUserByIDOrLogin(t.Context(), "dev")

	// Creating invite for existing user is already_exists.
	if rec := of.doReq(http.MethodPost, createInvite, bossCookie, "", map[string]any{"role": "USER_ROLE_MEMBER", "githubLogin": "dev"}); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate invite for existing user = %d, want 409", rec.Code)
	}

	// Demote dev to viewer. Dev's existing cookie immediately loses CreateJob.
	var demoted jidokav1.UpdateMemberResponse
	decodeCall(t, of.doReq(http.MethodPost, updateMember, bossCookie, "", map[string]any{"id": dev.ID, "role": "USER_ROLE_VIEWER"}), &demoted)
	if demoted.Member.Role != jidokav1.UserRole_USER_ROLE_VIEWER || demoted.Member.GithubLogin != "dev" {
		t.Fatalf("demoted = %v", demoted.Member)
	}
	if rec := of.doReq(http.MethodPost, "/api/jidoka.v1.JobService/CreateJob", devCookie, "", map[string]any{"key": "k2", "pipeline": "default", "repository": "owner/repo", "prompt": "hi"}); rec.Code != http.StatusForbidden {
		t.Fatalf("demoted member still ran job = %d, want 403", rec.Code)
	}

	// 3. Disabling dev (even with only 1 active admin) succeeds, revokes all active sessions, and blocks re-login.
	var disabled jidokav1.UpdateMemberResponse
	decodeCall(t, of.doReq(http.MethodPost, updateMember, bossCookie, "", map[string]any{"id": dev.ID, "disabled": true}), &disabled)
	if disabled.Member.DisabledAt == nil {
		t.Fatalf("disabled member = %v", disabled.Member)
	}
	if rec := of.doReq(http.MethodPost, "/api/jidoka.v1.IdentityService/GetMe", devCookie, "", map[string]any{}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("disabled user's existing session still worked = %d, want 401", rec.Code)
	}
	resp, disabledCookie := of.doOAuthLogin(t, "/", nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/#/sign-in?error=disabled" || disabledCookie != nil {
		t.Fatalf("disabled user re-login = %d loc=%q cookie=%+v", resp.StatusCode, resp.Header.Get("Location"), disabledCookie)
	}

	// Re-enabling dev allows them to sign in again.
	var enabled jidokav1.UpdateMemberResponse
	decodeCall(t, of.doReq(http.MethodPost, updateMember, bossCookie, "", map[string]any{"id": dev.ID, "disabled": false}), &enabled)
	if enabled.Member.DisabledAt != nil {
		t.Fatalf("re-enabled member = %v", enabled.Member)
	}
	resp, devCookie2 := of.doOAuthLogin(t, "/", nil)
	if resp.StatusCode != http.StatusFound || devCookie2 == nil {
		t.Fatalf("re-enabled user login failed: %d loc=%q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// 4. Concurrent last-admin guard: promote dev to admin, then concurrently try to disable BOTH boss and dev.
	if rec := of.doReq(http.MethodPost, updateMember, bossCookie, "", map[string]any{"id": dev.ID, "role": "USER_ROLE_ADMIN"}); rec.Code != http.StatusOK {
		t.Fatalf("promote dev = %d", rec.Code)
	}
	var wg sync.WaitGroup
	codes := make([]int, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		codes[0] = of.doReq(http.MethodPost, updateMember, devCookie2, "", map[string]any{"id": boss.ID, "disabled": true}).Code
	}()
	go func() {
		defer wg.Done()
		codes[1] = of.doReq(http.MethodPost, updateMember, bossCookie, "", map[string]any{"id": dev.ID, "disabled": true}).Code
	}()
	wg.Wait()
	members, err := of.identity.ListUsers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	activeAdmins := 0
	for _, m := range members {
		if m.Role == identity.UserRoleAdmin && m.DisabledAt == nil {
			activeAdmins++
		}
	}
	if activeAdmins < 1 {
		t.Fatalf("concurrent disables left %d active admins (codes=%v)", activeAdmins, codes)
	}

	// 5. Verify structured slog JSON audit events were emitted.
	logs := of.logs.String()
	for _, action := range []string{"invite.created", "invite.regenerated", "member.role_changed", "member.disabled", "member.enabled"} {
		if !strings.Contains(logs, `"action":"`+action+`"`) {
			t.Errorf("missing audit action %q in logs", action)
		}
	}
}

// Revoking an invite takes it out of the list and its link stops working.
func TestRevokingAnInviteEndsItsLink(t *testing.T) {
	of := newOAuthFixture(t, "github-id:1")
	of.gh.setIdentity(1, "boss", "Boss", "https://avatars.githubusercontent.com/u/1", []map[string]any{{"email": "boss@team.example", "primary": true, "verified": true}})
	_, bossCookie := of.doOAuthLogin(t, "/", nil)
	var created jidokav1.CreateInviteResponse
	decodeCall(t, of.doReq(http.MethodPost, "/api/jidoka.v1.TeamService/CreateInvite", bossCookie, "", map[string]any{"role": "USER_ROLE_VIEWER", "email": "obs@team.example"}), &created)
	secret := strings.TrimPrefix(created.InviteUrl, "https://jidoka.example.com/#/invite#")

	if rec := of.doReq(http.MethodPost, "/api/jidoka.v1.TeamService/RevokeInvite", bossCookie, "", map[string]any{"id": created.Invite.Id}); rec.Code != http.StatusOK {
		t.Fatalf("revoke = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := of.doReq(http.MethodPost, "/api/jidoka.v1.IdentityService/PrepareInvite", nil, "", map[string]string{"token": secret}); rec.Code != http.StatusNotFound {
		t.Fatalf("a revoked invite's link = %d, want 404", rec.Code)
	}
	var invites jidokav1.ListInvitesResponse
	decodeCall(t, of.doReq(http.MethodPost, "/api/jidoka.v1.TeamService/ListInvites", bossCookie, "", map[string]any{}), &invites)
	if len(invites.Invites) != 0 {
		t.Fatalf("invites = %v", invites.Invites)
	}
	if !strings.Contains(of.logs.String(), `"action":"invite.revoked"`) {
		t.Errorf("missing the invite.revoked audit event")
	}
}
