package controlplane_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/reflect/protoreflect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/identity"
)

func TestEveryMethodInTheContractStatesItsAccess(t *testing.T) {
	methods := planetest.Methods()
	if len(methods) == 0 {
		t.Fatal("the contract has no methods")
	}
	for _, method := range methods {
		if planetest.AccessOf(method) == tsunev1.Access_ACCESS_UNSPECIFIED {
			t.Errorf("%s has no (tsune.v1.access) option", method.FullName())
		}
	}
}

var publicAnswers = map[string]connect.Code{
	"tsune.v1.IdentityService.GetAuthStatus": 0,
	"tsune.v1.IdentityService.SignIn":        connect.CodeUnauthenticated,
	"tsune.v1.IdentityService.PrepareInvite": connect.CodeNotFound,
	"tsune.v1.ServerService.GetServer":       0,
}

func TestEveryMethodFollowsTheAccessInTheContract(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	// The public methods are limited by address, which a table of callers passes.
	p.Stores.Identity.SetSignInAttempts(1000)
	team := p.NewTeam(t)
	secret := func(token string, err error) *planetest.Client {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return p.WithToken(token)
	}

	type caller struct {
		name string
		*planetest.Client
		holds   tsunev1.Access
		refused connect.Code
	}
	callers := []caller{
		{name: "no token", Client: p.Anyone(), refused: connect.CodeUnauthenticated},
		{name: "a wrong token", Client: p.WithToken("wrong"), refused: connect.CodeUnauthenticated},
		{name: "a runner token", Client: secret(p.Stores.Identity.CreateToken(t.Context(), "vm", identity.RoleRunner)), refused: connect.CodePermissionDenied},
		{name: "a forge token", Client: secret(p.Stores.Identity.CreateForgeToken(t.Context(), "helper", []string{planetest.Repository}, team.Admin.User.ID)), refused: connect.CodePermissionDenied},
		{name: "a read token", Client: p.HostToken(t, "ci-read", identity.ScopeRead), holds: tsunev1.Access_ACCESS_READ, refused: connect.CodePermissionDenied},
		{name: "a run token", Client: p.HostToken(t, "ci-run", identity.ScopeRun), holds: tsunev1.Access_ACCESS_RUN, refused: connect.CodePermissionDenied},
		{name: "a full operator token", Client: p.HostToken(t, "ci-full", identity.ScopeAll), holds: tsunev1.Access_ACCESS_ADMIN},
		{name: "a token from before roles", Client: secret(p.Stores.Identity.CreateToken(t.Context(), "old", identity.RoleAll)), holds: tsunev1.Access_ACCESS_ADMIN},
		{name: "a viewer's session", Client: team.Viewer.Client, holds: tsunev1.Access_ACCESS_READ, refused: connect.CodePermissionDenied},
		{name: "a member's session", Client: team.Member.Client, holds: tsunev1.Access_ACCESS_RUN, refused: connect.CodePermissionDenied},
		{name: "an admin's session", Client: team.Admin.Client, holds: tsunev1.Access_ACCESS_ADMIN},
	}

	levels := map[tsunev1.Access]int{}
	methods := planetest.Methods()
	for _, method := range methods {
		access := planetest.AccessOf(method)
		levels[access]++
		for _, c := range callers {
			answer := c.Post(t, planetest.PathOf(method), map[string]any{})
			var reply struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			}
			_ = json.Unmarshal([]byte(answer.Body), &reply)
			got := codeOfStatus(answer.Status)
			if reply.Code != "" {
				if err := got.UnmarshalText([]byte(reply.Code)); err != nil {
					t.Fatalf("%s as %s: %v: %s", method.FullName(), c.name, err, answer.Body)
				}
			} else if answer.Status < http.StatusBadRequest {
				got = 0
			}
			switch access {
			case tsunev1.Access_ACCESS_PUBLIC:
				if want := publicAnswers[string(method.FullName())]; got != want {
					t.Errorf("%s as %s = %v, want %v, which every caller gets", method.FullName(), c.name, got, want)
				}
			case tsunev1.Access_ACCESS_READ, tsunev1.Access_ACCESS_RUN, tsunev1.Access_ACCESS_ADMIN:
				allowed := c.holds >= access
				letIn := got != connect.CodeUnauthenticated && (got != connect.CodePermissionDenied || strings.Contains(reply.Message, "browser sessions"))
				if allowed != letIn || (!allowed && got != c.refused) {
					t.Errorf("%s (%v) as %s = %v %q, want let in = %v, refusal %v", method.FullName(), access, c.name, got, reply.Message, allowed, c.refused)
				}
			case tsunev1.Access_ACCESS_FORGE:
				refused := c.refused
				if refused == 0 {
					refused = connect.CodePermissionDenied
				}
				if c.name == "a forge token" {
					refused = connect.CodeInvalidArgument
				}
				if got != refused {
					t.Errorf("%s as %s = %v %q, want %v", method.FullName(), c.name, got, reply.Message, refused)
				}
			default:
				t.Errorf("%s has access %v, which this table does not know", method.FullName(), access)
			}
		}
	}
	for _, access := range []tsunev1.Access{tsunev1.Access_ACCESS_PUBLIC, tsunev1.Access_ACCESS_READ, tsunev1.Access_ACCESS_RUN, tsunev1.Access_ACCESS_ADMIN, tsunev1.Access_ACCESS_FORGE} {
		if levels[access] == 0 {
			t.Errorf("no method has %v, so the table did not test it", access)
		}
	}
	for name := range publicAnswers {
		if !slices.ContainsFunc(methods, func(m protoreflect.MethodDescriptor) bool { return string(m.FullName()) == name }) {
			t.Errorf("%s is in publicAnswers and not in the contract", name)
		}
	}
	if _, err := planetest.Call(t, team.Viewer.Identity.GetMe, &tsunev1.GetMeRequest{}); planetest.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("GetMe after a viewer signed out: %v", err)
	}
}

func codeOfStatus(status int) connect.Code {
	switch status {
	case http.StatusUnauthorized:
		return connect.CodeUnauthenticated
	case http.StatusForbidden:
		return connect.CodePermissionDenied
	}
	return connect.CodeInternal
}

func TestProceduresAnswerPlainJSON(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	p.NewRunner(t, "runner-1").Look(t)
	const service = "/api/tsune.v1.RunnerService/"
	remove := map[string]string{"name": "runner-1"}
	for _, test := range []struct {
		name   string
		answer planetest.Answer
		status int
		says   []string
	}{
		{"GET", p.Operator.Get(t, service+"ListRunners?encoding=json&message=%7B%7D"), http.StatusOK, []string{`"name":"runner-1"`, `"lastContact"`}},
		{"POST", p.Operator.Post(t, service+"ListRunners", struct{}{}), http.StatusOK, []string{`"name":"runner-1"`}},
		{"removing an online runner", p.Operator.Post(t, service+"RemoveRunner", remove), http.StatusBadRequest, []string{`"failed_precondition"`}},
		{"unauthenticated", p.Anyone().Post(t, service+"RemoveRunner", remove), http.StatusUnauthorized, []string{`"unauthenticated"`}},
	} {
		for _, want := range test.says {
			if test.answer.Status != test.status || !strings.Contains(test.answer.Body, want) {
				t.Errorf("%s = %d: %s, want %d with %s", test.name, test.answer.Status, test.answer.Body, test.status, want)
			}
		}
	}
}

func TestAPIRefusesWhatItDoesNotServe(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	for _, test := range []struct {
		name   string
		answer planetest.Answer
		want   int
	}{
		{"an unknown procedure", p.Operator.Post(t, "/api/tsune.v1.RunnerService/Nope", nil), http.StatusNotFound},
		{"an unknown service", p.Operator.Post(t, "/api/tsune.v1.NoService/ListRunners", nil), http.StatusNotFound},
		{"a descriptor that is no method", p.Operator.Post(t, "/api/tsune.v1.Runner/ListRunners", nil), http.StatusNotFound},
		{"the route of the MCP server", p.Operator.Post(t, "/mcp", nil), http.StatusNotFound},
		{"the route a job took an answer on", p.Operator.Post(t, "/tsune/jobs/j_1/input", nil), http.StatusNotFound},
		{"a GET of a method with side effects", p.Operator.Get(t, "/api/tsune.v1.RunnerService/RemoveRunner?encoding=json&message=%7B%22name%22%3A%22x%22%7D"), http.StatusMethodNotAllowed},
	} {
		if test.answer.Status != test.want {
			t.Errorf("%s = %d: %s", test.name, test.answer.Status, test.answer.Body)
		}
	}
}

func TestAPICallsWithACookieMustBeSameOrigin(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	p.NewRunner(t, "runner-1")
	browser := p.SignIn(t, p.Operator.Token)
	post := func(path, body, origin string) int {
		t.Helper()
		request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, p.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		if origin != "" {
			request.Header.Set("Origin", origin)
			request.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		return browser.Do(t, request).Status
	}
	for _, test := range []struct{ path, body string }{
		{"/api/tsune.v1.RunnerService/RemoveRunner", `{"name":"nobody"}`},
		{"/api/tsune.v1.TokenService/CreateToken", `{"name":"evil","role":"TOKEN_ROLE_OPERATOR","scope":"TOKEN_SCOPE_FULL"}`},
		{"/api/tsune.v1.TokenService/RevokeToken", `{"name":"runner-1"}`},
		{"/api/tsune.v1.TokenService/RegenerateToken", `{"name":"runner-1"}`},
		{"/api/tsune.v1.SetupService/AddProject", `{"repository":"owner/evil"}`},
		{"/api/tsune.v1.TeamService/CreateInvite", `{"role":"USER_ROLE_ADMIN","githubLogin":"evil"}`},
		{"/api/tsune.v1.TeamService/UpdateMember", `{"id":"nobody","disabled":true}`},
		{"/api/tsune.v1.IdentityService/RevokeMySession", `{"id":"any"}`},
		{"/api/tsune.v1.IdentityService/SignOut", `{}`},
	} {
		if got := post(test.path, test.body, "https://evil.example"); got != http.StatusForbidden {
			t.Errorf("%s: a cross-origin POST = %d, want 403", test.path, got)
		}
	}
	names := []string{}
	for _, token := range planetest.Must(t, p.Operator.Tokens.ListTokens, &tsunev1.ListTokensRequest{}).Tokens {
		if names = append(names, token.Name); token.RevokedAt != nil {
			t.Errorf("a refused cross-origin call revoked %s", token.Name)
		}
	}
	if slices.Sort(names); !slices.Equal(names, []string{planetest.OperatorName, "runner-1"}) {
		t.Fatalf("tokens = %v after the refused cross-origin calls", names)
	}
	if projects := planetest.Must(t, p.Operator.Setup.GetSetup, &tsunev1.GetSetupRequest{}).Setup.Projects; len(projects) != 1 || projects[0].Repository != planetest.Repository {
		t.Fatalf("projects = %v, want only the one in the config", projects)
	}
	if got := browser.Post(t, "/api/tsune.v1.JobService/ListJobs", struct{}{}); got.Status != http.StatusOK {
		t.Fatalf("the cookie no longer works: %d", got.Status)
	}
	if got := post("/api/tsune.v1.RunnerService/RemoveRunner", `{"name":"nobody"}`, ""); got != http.StatusNotFound {
		t.Errorf("a same-origin POST with the cookie = %d, want 404 (no such runner)", got)
	}
}

func TestAPIRefusesABodyOverTheLimit(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	answer := p.Operator.Post(t, "/api/tsune.v1.RunnerService/RemoveRunner", map[string]string{"name": strings.Repeat("x", 1<<20)})
	if answer.Status != http.StatusTooManyRequests || answer.Field("code") != "resource_exhausted" {
		t.Fatalf("an oversized body = %d: %s", answer.Status, answer.Body)
	}
}
