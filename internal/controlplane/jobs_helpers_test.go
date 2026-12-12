package controlplane

import (
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// listJobsPath is a plain GET of ListJobs with an empty request, a read any
// signed-in caller can make.
const listJobsPath = "/api/jidoka.v1.JobService/ListJobs?encoding=json&message=%7B%7D"

// jobProcedure is the path of a JobService method, for a plain JSON call.
func jobProcedure(method string) string { return "/api/jidoka.v1.JobService/" + method }

// createJobBody is promptJob as the JSON a plain call sends.
func createJobBody(key string) map[string]any {
	return map[string]any{"key": key, "pipeline": "default", "repository": "owner/repo", "prompt": "Add a retry to the upload client"}
}

// jobClient and runClient are the generated Connect clients for JobService and
// RunService. A read goes as a GET, as the web app sends it.
func (f *fixture) jobClient() jidokav1connect.JobServiceClient {
	return jidokav1connect.NewJobServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
}

func (f *fixture) runClient() jidokav1connect.RunServiceClient {
	return jidokav1connect.NewRunServiceClient(f.http.Client(), f.http.URL+"/api", connect.WithHTTPGet())
}

// promptJob is a request to start a job on a prompt in owner/repo, with the
// pipeline the fixture serves by default.
func promptJob(key string) *jidokav1.CreateJobRequest {
	return &jidokav1.CreateJobRequest{
		Key:        key,
		Repository: "owner/repo",
		Pipeline:   "default",
		Work:       &jidokav1.CreateJobRequest_Prompt{Prompt: "Add a retry to the upload client\n\nSee ENG-142."},
	}
}

func (f *fixture) createJob(t *testing.T, token string, request *jidokav1.CreateJobRequest) (*jidokav1.CreateJobResponse, error) {
	t.Helper()
	response, err := f.jobClient().CreateJob(t.Context(), withToken(connect.NewRequest(request), token))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

// run starts a job on a prompt as the fixture's token and returns it.
func (f *fixture) run(t *testing.T, key string) *jidokav1.Job {
	t.Helper()
	f.connect(t)
	created, err := f.createJob(t, f.token, promptJob(key))
	if err != nil {
		t.Fatal(err)
	}
	if !created.Created {
		t.Fatalf("job for key %q existed already", key)
	}
	return created.Job
}

// runWith starts a job on a prompt with a pipeline, a repository and inputs, as
// the fixture's token, and returns the call's error as well.
func (f *fixture) runWith(t *testing.T, key, pipeline, repository, prompt string, inputs map[string]string) (*jidokav1.Job, error) {
	t.Helper()
	request := promptJob(key)
	request.Pipeline, request.Repository, request.Inputs = pipeline, repository, inputs
	request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: prompt}
	created, err := f.createJob(t, f.token, request)
	if err != nil {
		return nil, err
	}
	return created.Job, nil
}

// mustRunWith is runWith that fails the test on an error.
func (f *fixture) mustRunWith(t *testing.T, key, pipeline, repository, prompt string, inputs map[string]string) *jidokav1.Job {
	t.Helper()
	job, err := f.runWith(t, key, pipeline, repository, prompt, inputs)
	if err != nil {
		t.Fatalf("start job %s: %v", key, err)
	}
	return job
}

func (f *fixture) listJobs(t *testing.T, token string, request *jidokav1.ListJobsRequest) (*jidokav1.ListJobsResponse, error) {
	t.Helper()
	response, err := f.jobClient().ListJobs(t.Context(), withToken(connect.NewRequest(request), token))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

// jobList lists jobs as the fixture's token and fails the test on an error.
func (f *fixture) jobList(t *testing.T, request *jidokav1.ListJobsRequest) *jidokav1.ListJobsResponse {
	t.Helper()
	list, err := f.listJobs(t, f.token, request)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func (f *fixture) getJobAs(t *testing.T, id, token string) (*jidokav1.GetJobResponse, error) {
	t.Helper()
	response, err := f.jobClient().GetJob(t.Context(), withToken(connect.NewRequest(&jidokav1.GetJobRequest{JobId: id}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

// jobDetail is everything GetJob says about a job. It fails the test on an error.
func (f *fixture) jobDetail(t *testing.T, id string) *jidokav1.GetJobResponse {
	t.Helper()
	detail, err := f.getJobAs(t, id, f.token)
	if err != nil {
		t.Fatal(err)
	}
	return detail
}

// lacking is what GetJob says the closest online runner lacks of a queued
// job's run, or nil when no runner lacking something holds the job back.
func lacking(detail *jidokav1.GetJobResponse) *jidokav1.RunnerLacks {
	for _, reason := range detail.GetWait().GetReasons() {
		if lacks := reason.GetRunnerLacks(); lacks != nil {
			return lacks
		}
	}
	return nil
}

// getJob is the job GetJob returns. It fails the test on an error.
func (f *fixture) getJob(t *testing.T, id string) *jidokav1.Job {
	t.Helper()
	return f.jobDetail(t, id).Job
}

func (f *fixture) cancelJob(t *testing.T, id, token string) (*jidokav1.Job, error) {
	t.Helper()
	response, err := f.jobClient().CancelJob(t.Context(), withToken(connect.NewRequest(&jidokav1.CancelJobRequest{JobId: id}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Job, nil
}

func (f *fixture) rerunJob(t *testing.T, id, fromStep, token string) (*jidokav1.Job, error) {
	t.Helper()
	response, err := f.jobClient().RerunJob(t.Context(), withToken(connect.NewRequest(&jidokav1.RerunJobRequest{JobId: id, FromStep: fromStep}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Job, nil
}

func (f *fixture) replyJob(t *testing.T, id, message, token string) (*jidokav1.Job, error) {
	t.Helper()
	response, err := f.jobClient().ReplyJob(t.Context(), withToken(connect.NewRequest(&jidokav1.ReplyJobRequest{JobId: id, Message: message}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Job, nil
}

func (f *fixture) approveGate(t *testing.T, id, reason, token string) (*jidokav1.Job, error) {
	t.Helper()
	response, err := f.jobClient().ApproveGate(t.Context(), withToken(connect.NewRequest(&jidokav1.ApproveGateRequest{JobId: id, Reason: reason}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Job, nil
}

func (f *fixture) denyGate(t *testing.T, id, reason, token string) (*jidokav1.Job, error) {
	t.Helper()
	response, err := f.jobClient().DenyGate(t.Context(), withToken(connect.NewRequest(&jidokav1.DenyGateRequest{JobId: id, Reason: reason}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Job, nil
}

func (f *fixture) deleteJob(t *testing.T, id, token string) error {
	t.Helper()
	_, err := f.jobClient().DeleteJob(t.Context(), withToken(connect.NewRequest(&jidokav1.DeleteJobRequest{JobId: id}), token))
	return err
}

func (f *fixture) listRunEvents(t *testing.T, runID string, after int64, token string) (*jidokav1.ListRunEventsResponse, error) {
	t.Helper()
	response, err := f.runClient().ListRunEvents(t.Context(), withToken(connect.NewRequest(&jidokav1.ListRunEventsRequest{RunId: runID, AfterCursor: after}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

func (f *fixture) getRunPatch(t *testing.T, runID, token string) (*jidokav1.GetRunPatchResponse, error) {
	t.Helper()
	response, err := f.runClient().GetRunPatch(t.Context(), withToken(connect.NewRequest(&jidokav1.GetRunPatchRequest{RunId: runID}), token))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

// assign starts a job on a prompt with the title "T" and returns its job.
func (f *fixture) assign(t *testing.T, key string) jobstore.Job {
	t.Helper()
	f.connect(t)
	request := promptJob(key)
	request.Title = "T"
	request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Do it"}
	created, err := f.createJob(t, f.token, request)
	if err != nil {
		t.Fatal(err)
	}
	job, err := f.store.Job(t.Context(), created.Job.Id)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

// pipelineStepNames are the names of the steps GetJob shows for a job's pipeline.
func (f *fixture) pipelineStepNames(t *testing.T, id string) []string {
	t.Helper()
	var names []string
	for _, step := range f.jobDetail(t, id).Steps {
		names = append(names, step.Name)
	}
	return names
}
