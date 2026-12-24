package controlplane

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
)

func (f *fixture) setupClient() jidokav1connect.SetupServiceClient {
	return jidokav1connect.NewSetupServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
}

func (f *fixture) insightsClient() jidokav1connect.InsightsServiceClient {
	return jidokav1connect.NewInsightsServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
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

func (f *fixture) newToken(t *testing.T, name, role string) string {
	t.Helper()
	token, err := f.identity.CreateToken(t.Context(), name, role)
	if err != nil {
		t.Fatal(err)
	}
	return token
}
