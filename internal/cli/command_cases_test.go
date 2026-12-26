package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
)

const (
	secretToken = "tk-5e1f90"
	hostile     = "a\x1b[2J\u202e\u009b\x7f\r\nb"
	hostileLine = "a [2J     b"
)

var textAndJSON = [][]string{nil, {"--json"}}

type commandRun struct {
	code           int
	stdout, stderr string
}

func runCommand(t *testing.T, args ...string) commandRun {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	code := Execute(ctx, args, strings.NewReader(""), &stdout, &stderr, "test")
	if strings.Contains(stdout.String()+stderr.String(), secretToken) {
		t.Errorf("tsune %q shows the token: stdout = %q, stderr = %q", args, stdout.String(), stderr.String())
	}
	return commandRun{code, stdout.String(), stderr.String()}
}

func requireError(t *testing.T, got commandRun, code int, name string) string {
	t.Helper()
	requireNoControls(t, got.stderr)
	if got.code != code {
		t.Errorf("exit code = %d, want %d; stderr = %q", got.code, code, got.stderr)
	}
	if got.stdout != "" {
		t.Errorf("stdout = %q, want nothing", got.stdout)
	}
	return requireErrorObject(t, got, code, name)
}

func requireErrorObject(t *testing.T, got commandRun, code int, name string) string {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(got.stderr, "\n"), "\n")
	last := lines[len(lines)-1]
	decoder := json.NewDecoder(strings.NewReader(last))
	decoder.DisallowUnknownFields()
	var answer struct {
		Error *struct {
			Code     string `json:"code"`
			Message  string `json:"message"`
			ExitCode int    `json:"exitCode"`
		} `json:"error"`
	}
	if err := decoder.Decode(&answer); err != nil || answer.Error == nil || decoder.More() || !strings.HasSuffix(got.stderr, "\n") {
		t.Errorf("the last line of stderr is %q (%v), want {\"error\":{\"code\":%q,\"message\":...,\"exitCode\":%d}}", last, err, name, code)
		return ""
	}
	if answer.Error.Code != name || answer.Error.ExitCode != code {
		t.Errorf("the error is %+v, want the code %q and the exit code %d", *answer.Error, name, code)
	}
	if answer.Error.Message == "" || strings.HasPrefix(answer.Error.Message, "tsune: ") {
		t.Errorf("the message is %q, want text without the name of the program", answer.Error.Message)
	}
	return answer.Error.Message
}

func requireTextError(t *testing.T, got commandRun, code int) {
	t.Helper()
	requireNoControls(t, got.stderr)
	if got.code != code || got.stdout != "" || !strings.HasPrefix(got.stderr, "tsune: ") || strings.Contains(got.stderr, `{"error"`) {
		t.Errorf("exit code = %d, stdout = %q, stderr = %q; want %d, nothing on stdout and \"tsune: <message>\"", got.code, got.stdout, got.stderr, code)
	}
}

func requireJSONLayout(t *testing.T, stdout string) {
	t.Helper()
	requireNoControls(t, stdout)
	var want bytes.Buffer
	if err := json.Indent(&want, []byte(stdout), "", "  "); err != nil || !strings.HasPrefix(stdout, "{") {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, stdout)
	}
	if text := strings.TrimRight(want.String(), "\n") + "\n"; stdout != text {
		t.Errorf("stdout = %q, want an indent of 2 spaces and one last newline: %q", stdout, text)
	}
}

func requireMessage(t *testing.T, stdout string, want proto.Message) {
	t.Helper()
	encoded, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	requireJSONLayout(t, stdout)
	requireJSON(t, stdout, json.RawMessage(encoded))
}

type apiAnswers map[string]proto.Message

func serveAnswers(t *testing.T, answers apiAnswers, fallback http.HandlerFunc) *recordingServer {
	t.Helper()
	return recordCalls(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked, _ := io.ReadAll(r.Body)
		procedure := strings.TrimPrefix(r.URL.Path, "/api")
		answer, known := answers[procedure]
		if events, paged := answer.(*tsunev1.ListRunEventsResponse); paged {
			page := &tsunev1.ListRunEventsRequest{}
			if err := proto.Unmarshal(asked, page); err != nil {
				t.Error(err)
			}
			answer = eventsAfter(events.Events, page.AfterCursor, eventsAt)
		}
		if procedure == tsunev1connect.ServerServiceGetServerProcedure && !known {
			answer, known = &tsunev1.GetServerResponse{ApiRevision: clientRevision.Revision, OldestClientRevision: clientRevision.OldestAccepted}, true
		}
		if !known {
			fallback(w, r)
			return
		}
		contentType, encode := "application/proto", proto.Marshal
		if strings.Contains(r.Header.Get("Content-Type"), "json") {
			contentType, encode = "application/json", protojson.Marshal
		}
		body, err := encode(answer)
		if err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(body)
	}))
}

func writeMessage(t *testing.T, w http.ResponseWriter, message proto.Message) {
	body, err := proto.Marshal(message)
	if err != nil {
		t.Error(err)
	}
	w.Header().Set("Content-Type", "application/proto")
	_, _ = w.Write(body)
}

func refuseWith(code connect.Code, message string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": code.String(), "message": message})
	}
}

var printsNoTextOfTheServer = map[string]bool{"project add": true, "project remove": true}

var addsNotes = map[string]bool{"job list": true, "job log": true}

type commandCase struct {
	args    []string
	answers apiAnswers
	message proto.Message
}

func (c commandCase) at(url string, more ...string) []string {
	args := slices.Concat(c.args, more)
	if c.answers != nil {
		args = append(args, "--url", url, "--token", secretToken)
	}
	return args
}

func commandCases(t *testing.T) map[string]commandCase {
	t.Helper()
	clearServerVariables(t)
	directory := t.TempDir()
	config := "--config=" + writeConfigFile(t, directory, "config.yaml", "server:\n  database: jobs.db\ngithub:\n  handle: bot\n")
	candidate := t.TempDir()
	writeConfigFile(t, candidate, "prompts/rules.md", "Our rules.\n")
	clone := newBlamedClone(t)
	commit := clone.commit("one")

	reloaded := &tsunev1.ReloadResponse{Changed: []string{hostile}, Warnings: []string{hostile}}
	started := &tsunev1.StartEvalResponse{Eval: hostile, Jobs: []*tsunev1.EvalPair{{OriginalJobId: "j_1", EvalJobId: hostile, Trial: 1}}}
	report := evalWith(tsunev1.JobState_JOB_STATE_PR_READY)
	report.Eval.Name, report.Rows[0].Eval.JobId, report.Rows[0].Eval.Tokens = hostile, hostile, 48210
	compared := &tsunev1.CompareEvalsResponse{
		JobIds:   []string{hostile},
		Evals:    []*tsunev1.EvalSummary{{Name: "9c1e", Trials: []*tsunev1.EvalTrial{{Trial: 1, Jobs: 1}}}, {Name: "8b2d"}},
		Verdicts: []*tsunev1.EvalVerdict{{A: "9c1e", B: "8b2d", JudgedBy: tsunev1.EvalJudgedBy_EVAL_JUDGED_BY_MERGE_GATE}},
	}
	found := &tsunev1.FindJobsByCommitResponse{
		Commits: []*tsunev1.CommitJobs{{Commit: commit, PullRequests: []*tsunev1.JobPullRequest{{JobId: "j_1", Url: hostile}}}},
		Jobs:    []*tsunev1.FoundJob{{Job: &tsunev1.Job{Id: "j_1", Title: hostile}, Request: hostile}},
	}
	page := jobIn(jobID, tsunev1.JobState_JOB_STATE_WAITING, tsunev1.JobGroup_JOB_GROUP_NEEDS_PERSON)
	page.Job.Title = hostile
	page.Job.Gate = &tsunev1.Gate{Step: "approve", Message: hostile}
	page.Runs = []*tsunev1.Run{runIn(lastRun, tsunev1.RunState_RUN_STATE_WAITING)}
	one := int32(1)
	listed := &tsunev1.ListJobsResponse{Jobs: []*tsunev1.Job{page.Job}, Counts: &tsunev1.JobCounts{NeedsPerson: 1}, Total: 1, Limit: 20, DoneLimit: &one, DoneTotal: new(int32)}
	events := numbered(stepStarts(hostile), outputs("ok\n"))
	getJob := tsunev1connect.JobServiceGetJobProcedure
	begun := &tsunev1.CreateJobResponse{Job: page.Job, Created: true}
	setup := &tsunev1.Setup{Projects: []*tsunev1.Project{{Repository: "owner/repo", Source: tsunev1.ProjectSource_PROJECT_SOURCE_APP, Problem: hostile}}}
	shownSetup, added, removed := &tsunev1.GetSetupResponse{Setup: setup}, &tsunev1.AddProjectResponse{Setup: setup}, &tsunev1.RemoveProjectResponse{Setup: setup}
	acts := func(command, procedure string, answer proto.Message, more ...string) commandCase {
		return commandCase{append([]string{"job", command, jobID}, more...), apiAnswers{getJob: page, procedure: answer}, answer}
	}
	return map[string]commandCase{
		"job start":      {[]string{"job", "start", "--repo", "owner/repo", "Fix it"}, apiAnswers{tsunev1connect.JobServiceCreateJobProcedure: begun}, begun},
		"project list":   {[]string{"project", "list"}, apiAnswers{tsunev1connect.SetupServiceGetSetupProcedure: shownSetup}, shownSetup},
		"project add":    {[]string{"project", "add", "owner/repo"}, apiAnswers{tsunev1connect.SetupServiceAddProjectProcedure: added}, added},
		"project remove": {[]string{"project", "remove", "owner/repo", "--yes"}, apiAnswers{tsunev1connect.SetupServiceRemoveProjectProcedure: removed}, removed},

		"job list":     {[]string{"job", "list"}, apiAnswers{tsunev1connect.JobServiceListJobsProcedure: listed}, listed},
		"job show":     {[]string{"job", "show", jobID}, apiAnswers{getJob: page}, page},
		"job log":      {[]string{"job", "log", jobID}, apiAnswers{getJob: page, tsunev1connect.RunServiceListRunEventsProcedure: &tsunev1.ListRunEventsResponse{Events: events}}, nil},
		"reload":       {[]string{"reload"}, apiAnswers{tsunev1connect.PipelineServiceReloadProcedure: reloaded}, reloaded},
		"eval start":   {[]string{"eval", "start", "--factory", candidate, "j_1"}, apiAnswers{tsunev1connect.EvalServiceStartEvalProcedure: started}, started},
		"eval report":  {[]string{"eval", "report", "9c1e"}, apiAnswers{tsunev1connect.EvalServiceGetEvalProcedure: report}, report},
		"eval compare": {[]string{"eval", "compare", "9c1e", "8b2d"}, apiAnswers{tsunev1connect.EvalServiceGetEvalProcedure: report, tsunev1connect.EvalServiceCompareEvalsProcedure: compared}, compared},
		"blame":        {[]string{"blame", filepath.Join(clone.directory, "upload.go")}, apiAnswers{tsunev1connect.JobServiceFindJobsByCommitProcedure: found}, nil},
		"setup show":   {[]string{"setup", "show", config}, nil, nil},
		"setup diff":   {[]string{"setup", "diff", config}, nil, nil},
		"setup check":  {[]string{"setup", "check", config}, nil, nil},

		"job cancel": acts("cancel", tsunev1connect.JobServiceCancelJobProcedure, &tsunev1.CancelJobResponse{Job: page.Job}),
		"job rerun":  acts("rerun", tsunev1connect.JobServiceRerunJobProcedure, &tsunev1.RerunJobResponse{Job: page.Job}),
		"job reply":  acts("reply", tsunev1connect.JobServiceReplyJobProcedure, &tsunev1.ReplyJobResponse{Job: page.Job}, "Use the other API"),
		"job fork":   acts("fork", tsunev1connect.JobServiceForkJobProcedure, &tsunev1.ForkJobResponse{Job: page.Job, Created: true}),
		"job delete": acts("delete", tsunev1connect.JobServiceDeleteJobProcedure, &tsunev1.DeleteJobResponse{}, "--yes"),
	}
}

func serverCases(t *testing.T) map[string]commandCase {
	t.Helper()
	cases := commandCases(t)
	for path, call := range cases {
		if call.answers == nil {
			delete(cases, path)
		}
	}
	return cases
}

func visibleCommands(command *cobra.Command, visit func(path string, command *cobra.Command)) {
	for _, child := range command.Commands() {
		if !child.Hidden {
			visit(strings.TrimPrefix(child.CommandPath(), "tsune "), child)
			visibleCommands(child, visit)
		}
	}
}

func rootForTests() *cobra.Command {
	return newRootCommand(&commandOptions{stdin: strings.NewReader(""), stdout: io.Discard, stderr: io.Discard, version: "test"})
}
