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

func (f *fixture) repositories(token string) ([]string, error) {
	response, err := f.setupClient().ListRepositories(context.Background(), withToken(connect.NewRequest(&jidokav1.ListRepositoriesRequest{}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Repositories, nil
}

func (f *fixture) newToken(t *testing.T, name, role string) string {
	t.Helper()
	token, err := f.identity.CreateToken(t.Context(), name, role)
	if err != nil {
		t.Fatal(err)
	}
	return token
}
