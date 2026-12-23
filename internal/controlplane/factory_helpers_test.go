package controlplane

import (
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
)

func (f *fixture) pipelineClient() jidokav1connect.PipelineServiceClient {
	return jidokav1connect.NewPipelineServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
}

func (f *fixture) reloadAs(t *testing.T, token string) (*jidokav1.ReloadResponse, error) {
	t.Helper()
	response, err := f.pipelineClient().Reload(t.Context(), withToken(connect.NewRequest(&jidokav1.ReloadRequest{}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}
