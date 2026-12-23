package controlplane

import (
	"net/http"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func (f *fixture) runnerClient() jidokav1connect.RunnerServiceClient {
	return jidokav1connect.NewRunnerServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
}

func withToken[T any](request *connect.Request[T], token string) *connect.Request[T] {
	if token != "" {
		request.Header().Set("Authorization", "Bearer "+token)
	}
	return request
}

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
