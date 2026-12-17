package controlplane

import (
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
)

// A read is sent as a GET, as the web app sends it.
func (f *fixture) automationClient() jidokav1connect.AutomationServiceClient {
	return jidokav1connect.NewAutomationServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
}

func (f *fixture) pipelineClient() jidokav1connect.PipelineServiceClient {
	return jidokav1connect.NewPipelineServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
}

func (f *fixture) agentClient() jidokav1connect.AgentServiceClient {
	return jidokav1connect.NewAgentServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
}

func (f *fixture) listAutomationsAs(t *testing.T, token string) ([]*jidokav1.Automation, error) {
	t.Helper()
	response, err := f.automationClient().ListAutomations(t.Context(), withToken(connect.NewRequest(&jidokav1.ListAutomationsRequest{}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Automations, nil
}

func (f *fixture) automations(t *testing.T) []*jidokav1.Automation {
	t.Helper()
	automations, err := f.listAutomationsAs(t, f.token)
	if err != nil {
		t.Fatal(err)
	}
	return automations
}

func (f *fixture) createAutomation(t *testing.T, name string, spec *jidokav1.AutomationSpec) (*jidokav1.Automation, error) {
	t.Helper()
	response, err := f.automationClient().CreateAutomation(t.Context(), withToken(connect.NewRequest(&jidokav1.CreateAutomationRequest{Name: name, Spec: spec}), f.token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Automation, nil
}

func (f *fixture) updateAutomation(t *testing.T, name string, spec *jidokav1.AutomationSpec) (*jidokav1.Automation, error) {
	t.Helper()
	response, err := f.automationClient().UpdateAutomation(t.Context(), withToken(connect.NewRequest(&jidokav1.UpdateAutomationRequest{Name: name, Spec: spec}), f.token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Automation, nil
}

func (f *fixture) deleteAutomation(t *testing.T, name string) error {
	t.Helper()
	_, err := f.automationClient().DeleteAutomation(t.Context(), withToken(connect.NewRequest(&jidokav1.DeleteAutomationRequest{Name: name}), f.token))
	return err
}

func (f *fixture) runAutomation(t *testing.T, request *jidokav1.RunAutomationRequest) (*jidokav1.RunAutomationResponse, error) {
	t.Helper()
	response, err := f.automationClient().RunAutomation(t.Context(), withToken(connect.NewRequest(request), f.token))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

func (f *fixture) pipelines(t *testing.T) *jidokav1.ListPipelinesResponse {
	t.Helper()
	response, err := f.pipelineClient().ListPipelines(t.Context(), withToken(connect.NewRequest(&jidokav1.ListPipelinesRequest{}), f.token))
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg
}

func (f *fixture) pipeline(t *testing.T, name string) *jidokav1.Pipeline {
	t.Helper()
	for _, pipeline := range f.pipelines(t).Pipelines {
		if pipeline.Name == name {
			return pipeline
		}
	}
	return nil
}

func (f *fixture) agents(t *testing.T) []*jidokav1.Agent {
	t.Helper()
	response, err := f.agentClient().ListAgents(t.Context(), withToken(connect.NewRequest(&jidokav1.ListAgentsRequest{}), f.token))
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg.Agents
}

func (f *fixture) reloadAs(t *testing.T, token string) (*jidokav1.ReloadResponse, error) {
	t.Helper()
	response, err := f.pipelineClient().Reload(t.Context(), withToken(connect.NewRequest(&jidokav1.ReloadRequest{}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

func requireProtos[M proto.Message](t *testing.T, want, got []M) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("got %d messages, want %d:\n%v", len(got), len(want), got)
	}
	for i := range want {
		if !proto.Equal(want[i], got[i]) {
			t.Fatalf("message %d:\n got: %v\nwant: %v", i, prototext.Format(got[i]), prototext.Format(want[i]))
		}
	}
}

func automationSpec(prompt string) *jidokav1.AutomationSpec {
	return &jidokav1.AutomationSpec{Repository: "owner/repo", Pipeline: "default", Prompt: prompt}
}
