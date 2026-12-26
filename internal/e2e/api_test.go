package e2e

import (
	"net/http"
	"testing"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
)

func withToken[T any](request *connect.Request[T], token string) *connect.Request[T] {
	request.Header().Set("Authorization", "Bearer "+token)
	return request
}

func (s *system) jobClient() tsunev1connect.JobServiceClient {
	return tsunev1connect.NewJobServiceClient(http.DefaultClient, "http://"+s.address+"/api")
}

func (s *system) runClient() tsunev1connect.RunServiceClient {
	return tsunev1connect.NewRunServiceClient(http.DefaultClient, "http://"+s.address+"/api")
}

func (s *system) createJob(t *testing.T, request *tsunev1.CreateJobRequest) *tsunev1.Job {
	t.Helper()
	response, err := s.jobClient().CreateJob(t.Context(), withToken(connect.NewRequest(request), s.token))
	if err != nil || !response.Msg.Created {
		t.Fatalf("CreateJob = %v, err = %v", response, err)
	}
	return response.Msg.Job
}

func (s *system) createPromptJob(t *testing.T, key, pipeline, prompt string) *tsunev1.Job {
	t.Helper()
	return s.createJobOn(t, "owner/repo", key, pipeline, prompt)
}

func (s *system) createJobOn(t *testing.T, repository, key, pipeline, prompt string) *tsunev1.Job {
	t.Helper()
	return s.createJob(t, &tsunev1.CreateJobRequest{
		Key: key, Repository: repository, Pipeline: pipeline,
		Work: &tsunev1.CreateJobRequest_Prompt{Prompt: prompt},
	})
}

func (s *system) job(t *testing.T, id string) *tsunev1.Job {
	t.Helper()
	return s.jobDetail(t, id).Job
}

func (s *system) jobDetail(t *testing.T, id string) *tsunev1.GetJobResponse {
	t.Helper()
	response, err := s.jobClient().GetJob(t.Context(), withToken(connect.NewRequest(&tsunev1.GetJobRequest{JobId: id}), s.token))
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg
}

func (s *system) rerunJob(t *testing.T, id string) error {
	t.Helper()
	_, err := s.jobClient().RerunJob(t.Context(), withToken(connect.NewRequest(&tsunev1.RerunJobRequest{JobId: id}), s.token))
	return err
}
