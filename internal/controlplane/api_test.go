package controlplane

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// runnerClient is the generated Connect client for RunnerService, reads as GET.
func (f *fixture) runnerClient() jidokav1connect.RunnerServiceClient {
	return jidokav1connect.NewRunnerServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
}

func withToken[T any](request *connect.Request[T], token string) *connect.Request[T] {
	if token != "" {
		request.Header().Set("Authorization", "Bearer "+token)
	}
	return request
}

// codeOf is the Connect code of an error, or zero when there is none.
func codeOf(err error) connect.Code {
	if err == nil {
		return 0
	}
	return connect.CodeOf(err)
}

func (f *fixture) listRunners(t *testing.T, token string) *jidokav1.ListRunnersResponse {
	t.Helper()
	response, err := f.runnerClient().ListRunners(t.Context(), withToken(connect.NewRequest(&jidokav1.ListRunnersRequest{}), token))
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg
}

func (f *fixture) removeRunner(t *testing.T, name, token string) (*jidokav1.RemoveRunnerResponse, error) {
	t.Helper()
	response, err := f.runnerClient().RemoveRunner(t.Context(), withToken(connect.NewRequest(&jidokav1.RemoveRunnerRequest{Name: name}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

// A method with no access in the contract is closed, never open. This fails the
// build of the contract, so the closed method is found before anyone calls it.
func TestEveryMethodInTheContractStatesItsAccess(t *testing.T) {
	methods := contractMethods()
	if len(methods) == 0 {
		t.Fatal("the contract has no methods")
	}
	for _, method := range methods {
		if methodAccess(method) == jidokav1.Access_ACCESS_UNSPECIFIED {
			t.Errorf("%s has no (jidoka.v1.access) option", method.FullName())
		}
	}
}

// teamSessions signs in an admin, a member and a viewer, and returns the
// session cookie of each.
func (f *fixture) teamSessions(t *testing.T) (admin, member, viewer *http.Cookie) {
	t.Helper()
	ctx := t.Context()
	session := func(user identity.User) *http.Cookie {
		t.Helper()
		secret, _, err := f.identity.CreateUserSession(ctx, user.ID, "test", "127.0.0.1")
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: sessionCookie, Value: secret}
	}
	boss, err := f.identity.ResolveGitHubLogin(ctx, identity.GitHubProfile{ID: "1", Login: "boss"}, "github-id:1", "")
	if err != nil {
		t.Fatal(err)
	}
	invited := func(id, login, role string) *http.Cookie {
		t.Helper()
		invite, _, err := f.identity.CreateInvite(ctx, role, identity.GitHubAccount{ID: id, Login: login}, "", boss.User.ID)
		if err != nil {
			t.Fatal(err)
		}
		joined, err := f.identity.ResolveGitHubLogin(ctx, identity.GitHubProfile{ID: id, Login: login}, "", invite.ID)
		if err != nil {
			t.Fatal(err)
		}
		return session(joined.User)
	}
	return session(boss.User), invited("2", "dev", identity.UserRoleMember), invited("3", "obs", identity.UserRoleViewer)
}

// contractMethods are the methods of every jidoka.v1 service, with SignOut
// last, since it ends the session that calls it.
func contractMethods() []protoreflect.MethodDescriptor {
	var methods []protoreflect.MethodDescriptor
	protoregistry.GlobalFiles.RangeFilesByPackage("jidoka.v1", func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			for j := range service.Methods().Len() {
				methods = append(methods, service.Methods().Get(j))
			}
		}
		return true
	})
	slices.SortFunc(methods, func(a, b protoreflect.MethodDescriptor) int {
		return strings.Compare(string(a.FullName()), string(b.FullName()))
	})
	i := slices.IndexFunc(methods, func(m protoreflect.MethodDescriptor) bool { return m.FullName() == "jidoka.v1.IdentityService.SignOut" })
	signOut := methods[i]
	return append(slices.Delete(methods, i, i+1), signOut)
}

// procedureOf is the path of a method, as a plain JSON call sends it.
func procedureOf(method protoreflect.MethodDescriptor) string {
	return "/api/" + string(method.Parent().FullName()) + "/" + string(method.Name())
}

// publicAnswers is what a method the contract makes public says to every caller,
// on a plain fixture. A public method is never refused for having no
// credentials, so each has an answer of its own.
var publicAnswers = map[string]connect.Code{
	"jidoka.v1.IdentityService.GetAuthStatus": 0,
	"jidoka.v1.IdentityService.SignIn":        connect.CodeUnauthenticated,
	"jidoka.v1.IdentityService.PrepareInvite": connect.CodeNotFound,
}

// The access each method declares in the contract decides who may call it:
// every method, by every kind of token and every role a person signs in with.
// Each method is called with an empty request, so a caller that is let in meets
// the method's own validation, and one that is not meets the refusal first.
func TestEveryMethodFollowsTheAccessInTheContract(t *testing.T) {
	f := newFixture(t)
	// The public methods are limited by address, which a table of callers passes.
	f.server.identity.SetSignInAttempts(1000)
	admin, member, viewer := f.teamSessions(t)

	type caller struct {
		name, token string
		cookie      *http.Cookie
		// holds is the most access the caller has, and refused the code it is
		// refused with for a method that needs more.
		holds   jidokav1.Access
		refused connect.Code
	}
	callers := []caller{
		{name: "no token", refused: connect.CodeUnauthenticated},
		{name: "a wrong token", token: "wrong", refused: connect.CodeUnauthenticated},
		{name: "a runner token", token: f.newToken(t, "vm", identity.RoleRunner), refused: connect.CodePermissionDenied},
		{name: "a read token", token: f.newScopedToken(t, "ci-read", identity.ScopeRead), holds: jidokav1.Access_ACCESS_READ, refused: connect.CodePermissionDenied},
		{name: "a run token", token: f.newScopedToken(t, "ci-run", identity.ScopeRun), holds: jidokav1.Access_ACCESS_RUN, refused: connect.CodePermissionDenied},
		{name: "a full operator token", token: f.newScopedToken(t, "ci-full", identity.ScopeAll), holds: jidokav1.Access_ACCESS_ADMIN},
		{name: "a token from before roles", token: f.token, holds: jidokav1.Access_ACCESS_ADMIN},
		{name: "a viewer's session", cookie: viewer, holds: jidokav1.Access_ACCESS_READ, refused: connect.CodePermissionDenied},
		{name: "a member's session", cookie: member, holds: jidokav1.Access_ACCESS_RUN, refused: connect.CodePermissionDenied},
		{name: "an admin's session", cookie: admin, holds: jidokav1.Access_ACCESS_ADMIN},
	}

	levels := map[jidokav1.Access]int{}
	methods := contractMethods()
	for _, method := range methods {
		access := methodAccess(method)
		levels[access]++
		for _, c := range callers {
			response := curl(t, f.http.Config.Handler, http.MethodPost, f.http.URL+procedureOf(method), c.token, map[string]any{}, c.cookie)
			var reply struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			}
			_ = json.Unmarshal(response.Body.Bytes(), &reply)
			got := connectCode(response.Code)
			if reply.Code != "" {
				if err := got.UnmarshalText([]byte(reply.Code)); err != nil {
					t.Fatalf("%s as %s: %v: %s", method.FullName(), c.name, err, response.Body)
				}
			} else if response.Code < http.StatusBadRequest {
				got = 0
			}
			switch access {
			case jidokav1.Access_ACCESS_PUBLIC:
				if want := publicAnswers[string(method.FullName())]; got != want {
					t.Errorf("%s as %s = %v, want %v, which every caller gets", method.FullName(), c.name, got, want)
				}
			case jidokav1.Access_ACCESS_READ, jidokav1.Access_ACCESS_RUN, jidokav1.Access_ACCESS_ADMIN:
				allowed := c.holds >= access
				// A call about browser sessions is let in by a token and then told
				// to come as a browser.
				letIn := got != connect.CodeUnauthenticated && (got != connect.CodePermissionDenied || strings.Contains(reply.Message, "browser sessions"))
				if allowed != letIn || (!allowed && got != c.refused) {
					t.Errorf("%s (%v) as %s = %v %q, want let in = %v, refusal %v", method.FullName(), access, c.name, got, reply.Message, allowed, c.refused)
				}
			default:
				t.Errorf("%s has access %v, which this table does not know", method.FullName(), access)
			}
		}
	}
	for _, access := range []jidokav1.Access{jidokav1.Access_ACCESS_PUBLIC, jidokav1.Access_ACCESS_READ, jidokav1.Access_ACCESS_RUN, jidokav1.Access_ACCESS_ADMIN} {
		if levels[access] == 0 {
			t.Errorf("no method has %v, so the table did not test it", access)
		}
	}
	for name := range publicAnswers {
		if !slices.ContainsFunc(methods, func(m protoreflect.MethodDescriptor) bool { return string(m.FullName()) == name }) {
			t.Errorf("%s is in publicAnswers and not in the contract", name)
		}
	}
	// SignOut, called last, ended each session.
	if _, err := f.me("", viewer); codeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("GetMe after a viewer signed out: %v", err)
	}
}

// curl calls a procedure with JSON: a read as a GET, and a change as a POST.
func TestProceduresAnswerPlainJSON(t *testing.T) {
	f := newFixture(t)
	f.queueRun(t)
	response := f.call(t, http.MethodGet, "/api/jidoka.v1.RunnerService/ListRunners?encoding=json&message=%7B%7D", f.token, nil)
	body := response.Body.String()
	if response.Code != http.StatusOK || !strings.Contains(body, `"name":"runner-1"`) || !strings.Contains(body, `"lastContact"`) {
		t.Fatalf("GET = %d: %s", response.Code, body)
	}
	response = f.call(t, http.MethodPost, "/api/jidoka.v1.RunnerService/ListRunners", f.token, struct{}{})
	body = response.Body.String()
	if response.Code != http.StatusOK || !strings.Contains(body, `"name":"runner-1"`) {
		t.Fatalf("POST = %d: %s", response.Code, body)
	}
	response = f.call(t, http.MethodPost, "/api/jidoka.v1.RunnerService/RemoveRunner", f.token, map[string]string{"name": "runner-1"})
	body = response.Body.String()
	if response.Code != http.StatusBadRequest || !strings.Contains(body, `"failed_precondition"`) {
		t.Fatalf("removing an online runner = %d: %s", response.Code, body)
	}
	response = f.call(t, http.MethodPost, "/api/jidoka.v1.RunnerService/RemoveRunner", "", map[string]string{"name": "runner-1"})
	body = response.Body.String()
	if response.Code != http.StatusUnauthorized || !strings.Contains(body, `"unauthenticated"`) {
		t.Fatalf("unauthenticated = %d: %s", response.Code, body)
	}
}

func TestAPIRefusesWhatItDoesNotServe(t *testing.T) {
	f := newFixture(t)
	for _, test := range []struct {
		name, method, path string
		want               int
	}{
		{"an unknown procedure", http.MethodPost, "/api/jidoka.v1.RunnerService/Nope", http.StatusNotFound},
		{"an unknown service", http.MethodPost, "/api/jidoka.v1.NoService/ListRunners", http.StatusNotFound},
		{"a descriptor that is no method", http.MethodPost, "/api/jidoka.v1.Runner/ListRunners", http.StatusNotFound},
		// Jobs never wait for a person's answer, so nothing takes one.
		{"the route a job took an answer on", http.MethodPost, "/jidoka/jobs/j_1/input", http.StatusNotFound},
		// Connect serves a GET only for a method with no side effects, so a
		// cookie cannot change anything from a link or an image.
		{"a GET of a method with side effects", http.MethodGet, "/api/jidoka.v1.RunnerService/RemoveRunner?encoding=json&message=%7B%22name%22%3A%22x%22%7D", http.StatusMethodNotAllowed},
	} {
		response := f.call(t, test.method, test.path, f.token, nil)
		if response.Code != test.want {
			t.Errorf("%s = %d: %s", test.name, response.Code, response.Body)
		}
	}
}

// A signed-in browser's POST must come from this site: a cookie alone does not
// authorize a call from another origin, as it does not on any other route. That
// holds for every method that changes something, not only the runner ones.
func TestAPICallsWithACookieMustBeSameOrigin(t *testing.T) {
	f := newFixture(t)
	cookie := f.signInCookie(t, f.token)
	post := func(path, body, origin string) int {
		t.Helper()
		request, err := http.NewRequest(http.MethodPost, f.http.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(cookie)
		if origin != "" {
			request.Header.Set("Origin", origin)
			request.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		response, err := f.http.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		return response.StatusCode
	}
	for _, test := range []struct{ path, body string }{
		{"/api/jidoka.v1.RunnerService/RemoveRunner", `{"name":"nobody"}`},
		{"/api/jidoka.v1.TokenService/CreateToken", `{"name":"evil","role":"TOKEN_ROLE_OPERATOR","scope":"TOKEN_SCOPE_FULL"}`},
		{"/api/jidoka.v1.TokenService/RevokeToken", `{"name":"runner-1"}`},
		{"/api/jidoka.v1.TokenService/RegenerateToken", `{"name":"runner-1"}`},
		{"/api/jidoka.v1.SetupService/AddProject", `{"repository":"owner/evil"}`},
		{"/api/jidoka.v1.TeamService/CreateInvite", `{"role":"USER_ROLE_ADMIN","githubLogin":"evil"}`},
		{"/api/jidoka.v1.TeamService/UpdateMember", `{"id":"nobody","disabled":true}`},
		{"/api/jidoka.v1.IdentityService/RevokeMySession", `{"id":"any"}`},
		{"/api/jidoka.v1.IdentityService/SignOut", `{}`},
	} {
		if got := post(test.path, test.body, "https://evil.example"); got != http.StatusForbidden {
			t.Errorf("%s: a cross-origin POST = %d, want 403", test.path, got)
		}
	}
	// Nothing of it happened, and the cookie still signs in.
	tokens, err := f.listTokens(f.token)
	if err != nil || tokenByName(tokens, "evil") != nil || tokenByName(tokens, "runner-1").RevokedAt != nil {
		t.Fatalf("a refused cross-origin call changed the tokens: %v, err = %v", tokens, err)
	}
	if projects, err := f.server.factoryStore.Projects(t.Context()); err != nil || len(projects) != 0 {
		t.Fatalf("projects = %v, err = %v", projects, err)
	}
	if got := f.call(t, http.MethodGet, listJobsPath, "", nil, cookie); got.Code != http.StatusOK {
		t.Fatalf("the cookie no longer works: %d", got.Code)
	}
	if got := post("/api/jidoka.v1.RunnerService/RemoveRunner", `{"name":"nobody"}`, ""); got != http.StatusNotFound {
		t.Errorf("a same-origin POST with the cookie = %d, want 404 (no such runner)", got)
	}
}

// A body over the limit is refused, as the REST routes refuse one.
func TestAPIRefusesABodyOverTheLimit(t *testing.T) {
	f := newFixture(t)
	body := `{"name":"` + strings.Repeat("x", maxRequestBytes) + `"}`
	response := f.call(t, http.MethodPost, "/api/jidoka.v1.RunnerService/RemoveRunner", f.token, []byte(body))
	if response.Code != http.StatusTooManyRequests || !strings.Contains(response.Body.String(), "resource_exhausted") {
		t.Fatalf("an oversized body = %d: %s", response.Code, response.Body)
	}
}
