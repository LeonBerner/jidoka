package controlplane

import (
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/tickets"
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
	methods := 0
	protoregistry.GlobalFiles.RangeFilesByPackage("jidoka.v1", func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			for j := range service.Methods().Len() {
				method := service.Methods().Get(j)
				methods++
				if methodAccess(method) == jidokav1.Access_ACCESS_UNSPECIFIED {
					t.Errorf("%s has no (jidoka.v1.access) option", method.FullName())
				}
			}
		}
		return true
	})
	if methods == 0 {
		t.Fatal("the contract has no methods")
	}
}

func TestRunnerServiceFollowsTheAccessInTheContract(t *testing.T) {
	f := newFixture(t)
	reader, err := f.store.CreateScopedToken(t.Context(), "ci-read", tickets.RoleOperator, tickets.ScopeRead)
	if err != nil {
		t.Fatal(err)
	}
	runner := f.newToken(t, "vm", tickets.RoleRunner)
	list := func(token string) connect.Code {
		_, err := f.runnerClient().ListRunners(t.Context(), withToken(connect.NewRequest(&jidokav1.ListRunnersRequest{}), token))
		return codeOf(err)
	}
	for _, test := range []struct {
		name  string
		token string
		want  connect.Code
	}{
		{"no token", "", connect.CodeUnauthenticated},
		{"a wrong token", "wrong", connect.CodeUnauthenticated},
		{"a runner token", runner, connect.CodePermissionDenied},
		{"a read token", reader, 0},
		{"a full token", f.token, 0},
	} {
		if got := list(test.token); got != test.want {
			t.Errorf("ListRunners with %s = %v, want %v", test.name, got, test.want)
		}
	}
	// ACCESS_ADMIN is a full-scope token: a read token is not enough.
	if _, err := f.removeRunner(t, "nobody", reader); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("RemoveRunner with a read token = %v", err)
	}
	if _, err := f.removeRunner(t, "nobody", f.token); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("RemoveRunner of an unknown runner = %v", err)
	}
}

// curl calls a procedure with JSON: a read as a GET, and a change as a POST.
func TestProceduresAnswerPlainJSON(t *testing.T) {
	f := newFixture(t)
	f.queueRun(t)
	response, body := f.callRaw(t, http.MethodGet, "/api/jidoka.v1.RunnerService/ListRunners?encoding=json&message=%7B%7D", f.token, "", nil)
	if response.StatusCode != http.StatusOK || !strings.Contains(string(body), `"name":"runner-1"`) || !strings.Contains(string(body), `"lastContact"`) {
		t.Fatalf("GET = %d: %s", response.StatusCode, body)
	}
	response, body = f.call(t, http.MethodPost, "/api/jidoka.v1.RunnerService/ListRunners", f.token, struct{}{})
	if response.StatusCode != http.StatusOK || !strings.Contains(string(body), `"name":"runner-1"`) {
		t.Fatalf("POST = %d: %s", response.StatusCode, body)
	}
	response, body = f.call(t, http.MethodPost, "/api/jidoka.v1.RunnerService/RemoveRunner", f.token, map[string]string{"name": "runner-1"})
	if response.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"failed_precondition"`) {
		t.Fatalf("removing an online runner = %d: %s", response.StatusCode, body)
	}
	response, body = f.call(t, http.MethodPost, "/api/jidoka.v1.RunnerService/RemoveRunner", "", map[string]string{"name": "runner-1"})
	if response.StatusCode != http.StatusUnauthorized || !strings.Contains(string(body), `"unauthenticated"`) {
		t.Fatalf("unauthenticated = %d: %s", response.StatusCode, body)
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
		// Connect serves a GET only for a method with no side effects, so a
		// cookie cannot change anything from a link or an image.
		{"a GET of a method with side effects", http.MethodGet, "/api/jidoka.v1.RunnerService/RemoveRunner?encoding=json&message=%7B%22name%22%3A%22x%22%7D", http.StatusMethodNotAllowed},
	} {
		response, body := f.call(t, test.method, test.path, f.token, nil)
		if response.StatusCode != test.want {
			t.Errorf("%s = %d: %s", test.name, response.StatusCode, body)
		}
	}
}

// A signed-in browser's POST must come from this site: a cookie alone does not
// authorize a call from another origin, as it does not on any other route.
func TestAPICallsWithACookieMustBeSameOrigin(t *testing.T) {
	f := newFixture(t)
	cookie := f.signInCookie(t, f.token)
	post := func(origin string) int {
		t.Helper()
		request, err := http.NewRequest(http.MethodPost, f.http.URL+"/api/jidoka.v1.RunnerService/RemoveRunner", strings.NewReader(`{"name":"nobody"}`))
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
	if got := post("https://evil.example"); got != http.StatusForbidden {
		t.Errorf("a cross-origin POST = %d, want 403", got)
	}
	if got := post(""); got != http.StatusNotFound {
		t.Errorf("a same-origin POST with the cookie = %d, want 404 (no such runner)", got)
	}
}

// A body over the limit is refused, as the REST routes refuse one.
func TestAPIRefusesABodyOverTheLimit(t *testing.T) {
	f := newFixture(t)
	body := `{"name":"` + strings.Repeat("x", maxRequestBytes) + `"}`
	response, data := f.callRaw(t, http.MethodPost, "/api/jidoka.v1.RunnerService/RemoveRunner", f.token, "application/json", []byte(body))
	if response.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(data), "resource_exhausted") {
		t.Fatalf("an oversized body = %d: %s", response.StatusCode, data)
	}
}
