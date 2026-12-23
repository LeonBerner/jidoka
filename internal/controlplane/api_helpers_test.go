package controlplane

import (
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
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
