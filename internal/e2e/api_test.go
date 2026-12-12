package e2e

import (
	"net/http"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
)

func withToken[T any](request *connect.Request[T], token string) *connect.Request[T] {
	request.Header().Set("Authorization", "Bearer "+token)
	return request
}

func (s *system) jobClient() jidokav1connect.JobServiceClient {
	return jidokav1connect.NewJobServiceClient(http.DefaultClient, "http://"+s.address+"/api")
}

func (s *system) runClient() jidokav1connect.RunServiceClient {
	return jidokav1connect.NewRunServiceClient(http.DefaultClient, "http://"+s.address+"/api")
}

// createJob starts a job through JobService.CreateJob, as the runner's token.
func (s *system) createJob(t *testing.T, request *jidokav1.CreateJobRequest) *jidokav1.Job {
	t.Helper()
	response, err := s.jobClient().CreateJob(t.Context(), withToken(connect.NewRequest(request), s.token))
	if err != nil || !response.Msg.Created {
		t.Fatalf("CreateJob = %v, err = %v", response, err)
	}
	return response.Msg.Job
}

// createPromptJob starts a job on owner/repo from a prompt.
func (s *system) createPromptJob(t *testing.T, key, pipeline, prompt string) *jidokav1.Job {
	t.Helper()
	return s.createJobOn(t, "owner/repo", key, pipeline, prompt)
}

// createJobOn starts a job on a repository from a prompt.
func (s *system) createJobOn(t *testing.T, repository, key, pipeline, prompt string) *jidokav1.Job {
	t.Helper()
	return s.createJob(t, &jidokav1.CreateJobRequest{
		Key: key, Repository: repository, Pipeline: pipeline,
		Work: &jidokav1.CreateJobRequest_Prompt{Prompt: prompt},
	})
}

// job reads a job through JobService.GetJob.
func (s *system) job(t *testing.T, id string) *jidokav1.Job {
	t.Helper()
	return s.jobDetail(t, id).Job
}

// jobDetail is everything GetJob says about a job.
func (s *system) jobDetail(t *testing.T, id string) *jidokav1.GetJobResponse {
	t.Helper()
	response, err := s.jobClient().GetJob(t.Context(), withToken(connect.NewRequest(&jidokav1.GetJobRequest{JobId: id}), s.token))
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg
}

func (s *system) rerunJob(t *testing.T, id string) error {
	t.Helper()
	_, err := s.jobClient().RerunJob(t.Context(), withToken(connect.NewRequest(&jidokav1.RerunJobRequest{JobId: id}), s.token))
	return err
}
