package controlplane

import (
	"context"
	"net/http"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/config"
)

func (f *fixture) identityClient() jidokav1connect.IdentityServiceClient {
	return jidokav1connect.NewIdentityServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
}

func (f *fixture) teamClient() jidokav1connect.TeamServiceClient {
	return jidokav1connect.NewTeamServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
}

func (f *fixture) tokenClient() jidokav1connect.TokenServiceClient {
	return jidokav1connect.NewTokenServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
}

func (f *fixture) setupClient() jidokav1connect.SetupServiceClient {
	return jidokav1connect.NewSetupServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
}

func (f *fixture) insightsClient() jidokav1connect.InsightsServiceClient {
	return jidokav1connect.NewInsightsServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
}

func asSession[T any](request *connect.Request[T], cookie *http.Cookie) *connect.Request[T] {
	request.Header().Set("Cookie", (&http.Cookie{Name: cookie.Name, Value: cookie.Value}).String())
	return request
}

func sessionCookieIn(header http.Header) *http.Cookie {
	return findCookie(&http.Response{Header: header})
}

func (f *fixture) signIn(t *testing.T, token string) (*connect.Response[jidokav1.SignInResponse], *http.Cookie, error) {
	t.Helper()
	response, err := f.identityClient().SignIn(t.Context(), connect.NewRequest(&jidokav1.SignInRequest{Token: token}))
	if err != nil {
		return nil, nil, err
	}
	return response, sessionCookieIn(response.Header()), nil
}

func (f *fixture) me(token string, cookie *http.Cookie) (*jidokav1.GetMeResponse, error) {
	request := withToken(connect.NewRequest(&jidokav1.GetMeRequest{}), token)
	if cookie != nil {
		asSession(request, cookie)
	}
	response, err := f.identityClient().GetMe(context.Background(), request)
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

func (f *fixture) getSetup(t *testing.T, refresh bool) *jidokav1.Setup {
	t.Helper()
	response, err := f.setupClient().GetSetup(t.Context(), withToken(connect.NewRequest(&jidokav1.GetSetupRequest{Refresh: refresh}), f.token))
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg.Setup
}

func (f *fixture) addProject(t *testing.T, repository string) (*jidokav1.Setup, error) {
	t.Helper()
	response, err := f.setupClient().AddProject(t.Context(), withToken(connect.NewRequest(&jidokav1.AddProjectRequest{Repository: repository}), f.token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Setup, nil
}

func (f *fixture) removeProject(t *testing.T, repository string) (*jidokav1.Setup, error) {
	t.Helper()
	response, err := f.setupClient().RemoveProject(t.Context(), withToken(connect.NewRequest(&jidokav1.RemoveProjectRequest{Repository: repository}), f.token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Setup, nil
}

func (f *fixture) githubSettings(t *testing.T, refresh bool) *jidokav1.GetGitHubSettingsResponse {
	t.Helper()
	response, err := f.setupClient().GetGitHubSettings(t.Context(), withToken(connect.NewRequest(&jidokav1.GetGitHubSettingsRequest{Refresh: refresh}), f.token))
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg
}

func (f *fixture) linearSettings(t *testing.T) *jidokav1.GetLinearSettingsResponse {
	t.Helper()
	response, err := f.setupClient().GetLinearSettings(t.Context(), withToken(connect.NewRequest(&jidokav1.GetLinearSettingsRequest{}), f.token))
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg
}

func (f *fixture) repositories(token string) ([]string, error) {
	response, err := f.setupClient().ListRepositories(context.Background(), withToken(connect.NewRequest(&jidokav1.ListRepositoriesRequest{}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Repositories, nil
}

func (f *fixture) listTokens(token string) ([]*jidokav1.Token, error) {
	response, err := f.tokenClient().ListTokens(context.Background(), withToken(connect.NewRequest(&jidokav1.ListTokensRequest{}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Tokens, nil
}

func (f *fixture) createToken(t *testing.T, request *jidokav1.CreateTokenRequest) (*connect.Response[jidokav1.CreateTokenResponse], error) {
	t.Helper()
	return f.tokenClient().CreateToken(t.Context(), withToken(connect.NewRequest(request), f.token))
}

func (f *fixture) mustCreateToken(t *testing.T, name string, role jidokav1.TokenRole, scope jidokav1.TokenScope) *jidokav1.CreateTokenResponse {
	t.Helper()
	response, err := f.createToken(t, &jidokav1.CreateTokenRequest{Name: name, Role: role, Scope: scope})
	if err != nil {
		t.Fatalf("create token %s: %v", name, err)
	}
	return response.Msg
}

func (f *fixture) getStats(t *testing.T, request *jidokav1.GetStatsRequest) *jidokav1.GetStatsResponse {
	t.Helper()
	response, err := f.insightsClient().GetStats(t.Context(), withToken(connect.NewRequest(request), f.token))
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg
}

func (f *fixture) getLedger(t *testing.T, token string, request *jidokav1.GetLedgerRequest) *jidokav1.GetLedgerResponse {
	t.Helper()
	response, err := f.insightsClient().GetLedger(t.Context(), withToken(connect.NewRequest(request), token))
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg
}

func tokenByName(tokens []*jidokav1.Token, name string) *jidokav1.Token {
	for _, token := range tokens {
		if token.Name == name {
			return token
		}
	}
	return nil
}

func (f *fixture) listing(repositories []string, projects map[string]config.Project) {
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	f.server.config.GitHub.Repositories = repositories
	f.server.config.Projects = projects
	f.server.intake.Update(f.server.config.Server.EffectiveDefaultPipeline(), repositories, f.server.factory.Pipeline)
}
