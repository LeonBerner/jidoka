//go:build darwin || linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
)

func serveCommands(t *testing.T, server revision.Side, call http.HandlerFunc) string {
	t.Helper()
	listening := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.URL.Path == "/api"+tsunev1connect.ServerServiceGetServerProcedure {
			answerWith(t, w, &tsunev1.GetServerResponse{ApiRevision: server.Revision, OldestClientRevision: server.OldestAccepted})
			return
		}
		call(w, r)
	}))
	t.Cleanup(listening.Close)
	return listening.URL
}

func answerWith(t *testing.T, w http.ResponseWriter, message proto.Message) {
	body, err := proto.Marshal(message)
	if err != nil {
		t.Error(err)
	}
	w.Header().Set("Content-Type", "application/proto")
	_, _ = w.Write(body)
}

func refuseWith(code connect.Code) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": code.String(), "message": "the reason"})
	}
}

func personCommand(t *testing.T, binary, url string, args ...string) (command *exec.Cmd, stdout, stderr *bytes.Buffer) {
	t.Helper()
	stdout, stderr = &bytes.Buffer{}, &bytes.Buffer{}
	// A command with no --url can look for the server of a person.
	command = exec.CommandContext(t.Context(), binary, append(args, "--url", url, "--token", "operator")...)
	command.Dir = t.TempDir()
	command.Env = []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}
	command.Stdout, command.Stderr = stdout, stderr
	return command, stdout, stderr
}

func requireExitCode(t *testing.T, err error, stderr string, exit int) {
	t.Helper()
	code := 0
	if ended, failed := errors.AsType[*exec.ExitError](err); failed {
		code = ended.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	if code != exit {
		t.Errorf("exit code = %d, want %d; stderr = %q", code, exit, stderr)
	}
}

func requireJSONExit(t *testing.T, err error, stdout, stderr string, exit int, name string) {
	t.Helper()
	requireExitCode(t, err, stderr, exit)
	if exit == 0 {
		if !json.Valid([]byte(stdout)) || stderr != "" {
			t.Errorf("stdout = %q, stderr = %q; want only JSON on stdout", stdout, stderr)
		}
		return
	}
	var answer struct {
		Error struct {
			Code, Message string
			ExitCode      int
		}
	}
	if err := json.Unmarshal([]byte(stderr), &answer); err != nil || answer.Error.Code != name || answer.Error.Message == "" || answer.Error.ExitCode != exit || strings.Count(stderr, "\n") != 1 {
		t.Errorf("stderr = %q (%v), want one line of JSON with the code %q, a message and the exit code %d", stderr, err, name, exit)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
}

func TestTheProgramExitsWithACodeThatSaysWhatToDoNext(t *testing.T) {
	binary := buildBinary(t)
	works := func(w http.ResponseWriter, _ *http.Request) { answerWith(t, w, &tsunev1.ReloadResponse{}) }
	stopped := httptest.NewServer(http.NotFoundHandler())
	stopped.Close()
	reload := []string{"reload"}
	for name, test := range map[string]struct {
		url  string
		args []string
		exit int
		code string
	}{
		"done":                         {serveCommands(t, revision.Client(), works), reload, 0, ""},
		"a fault in the server":        {serveCommands(t, revision.Client(), refuseWith(connect.CodeInternal)), reload, 1, "failed"},
		"wrong use":                    {stopped.URL, []string{"reload", "--nope"}, 2, "usage"},
		"no such eval":                 {serveCommands(t, revision.Client(), refuseWith(connect.CodeNotFound)), []string{"eval", "report", "9c1e"}, 3, "not_found"},
		"not in this state":            {serveCommands(t, revision.Client(), refuseWith(connect.CodeFailedPrecondition)), reload, 4, "refused"},
		"nothing listens":              {stopped.URL, reload, 5, "unreachable"},
		"the forge gives no answer":    {serveCommands(t, revision.Client(), refuseWith(connect.CodeUnavailable)), reload, 5, "unavailable"},
		"a person who may not do this": {serveCommands(t, revision.Client(), refuseWith(connect.CodePermissionDenied)), reload, 6, "not_allowed"},
		"a server from another time":   {serveCommands(t, revision.Side{}, works), reload, 7, "revision"},
	} {
		t.Run(name, func(t *testing.T) {
			command, _, stderr := personCommand(t, binary, test.url, test.args...)
			err := command.Run()
			requireExitCode(t, err, stderr.String(), test.exit)

			command, stdout, stderr := personCommand(t, binary, test.url, append(test.args, "--json")...)
			err = command.Run()
			requireJSONExit(t, err, stdout.String(), stderr.String(), test.exit, test.code)
		})
	}
}

func TestASignalEndsACommandWithItsOwnExitCode(t *testing.T) {
	binary := buildBinary(t)
	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(signal.String(), func(t *testing.T) {
			asked := make(chan struct{}, 1)
			url := serveCommands(t, revision.Client(), func(_ http.ResponseWriter, r *http.Request) {
				asked <- struct{}{}
				<-r.Context().Done()
			})
			command, stdout, stderr := personCommand(t, binary, url, "eval", "report", "--wait", "--json", "9c1e")
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			ended := make(chan error, 1)
			go func() { ended <- command.Wait() }()
			select {
			case <-asked:
				if err := command.Process.Signal(signal); err != nil {
					t.Error(err)
				}
			case err := <-ended:
				t.Fatalf("the command ended before it asked the server: %v, stderr = %q", err, stderr.String())
			}
			requireJSONExit(t, <-ended, stdout.String(), stderr.String(), 130, "interrupted")
		})
	}
}

func TestASignalEndsACommandWithoutJSONWithTheSameExitCode(t *testing.T) {
	asked := make(chan struct{}, 1)
	url := serveCommands(t, revision.Client(), func(_ http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		<-r.Context().Done()
	})
	command, _, stderr := personCommand(t, buildBinary(t), url, "reload")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	<-asked
	if err := command.Process.Signal(syscall.SIGINT); err != nil {
		t.Error(err)
	}
	err := command.Wait()
	requireExitCode(t, err, stderr.String(), 130)
}

func TestASignalEndsACommandThatWaitsForAReaderOfItsAnswer(t *testing.T) {
	binary := buildBinary(t)
	large := &tsunev1.ReloadResponse{Changed: []string{strings.Repeat("x", 1<<20)}}
	url := serveCommands(t, revision.Client(), func(w http.ResponseWriter, _ *http.Request) { answerWith(t, w, large) })
	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(signal.String(), func(t *testing.T) {
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			command, _, stderr := personCommand(t, binary, url, "reload", "--json")
			command.Stdout = writer
			err = command.Start()
			_ = writer.Close()
			if err != nil {
				t.Fatal(err)
			}
			ended := make(chan error, 1)
			go func() { ended <- command.Wait() }()
			// The first byte shows that the write began, and the rest is larger than a pipe.
			if _, err := io.ReadFull(reader, make([]byte, 1)); err != nil {
				t.Fatalf("the command wrote no answer: %v", err)
			}
			if err := command.Process.Signal(signal); err != nil {
				t.Error(err)
			}
			select {
			case err := <-ended:
				requireJSONExit(t, err, "", stderr.String(), 130, "interrupted")
			case <-time.After(5 * time.Second):
				_ = command.Process.Kill()
				<-ended
				t.Errorf("%s did not end the command in 5 seconds", signal)
			}
		})
	}
}

func TestASignalWhileTheAnswerWaitsLeavesTheIDOfTheNewJob(t *testing.T) {
	const id = "j_5be2d863b6ca1daf"
	binary := buildBinary(t)
	started := &tsunev1.CreateJobResponse{Created: true, Job: &tsunev1.Job{Id: id, Repository: strings.Repeat("x", 1<<20)}}
	url := serveCommands(t, revision.Client(), func(w http.ResponseWriter, _ *http.Request) { answerWith(t, w, started) })
	for _, form := range [][]string{nil, {"--json"}} {
		t.Run(strings.Join(form, " "), func(t *testing.T) {
			command, _, stderr := personCommand(t, binary, url, append([]string{"job", "start", "--repo", "acme/shop", "Fix it"}, form...)...)
			command.Stdout = nil
			output, err := command.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = command.Process.Kill() }()
			// The first byte shows that the write began, and the rest is larger than a pipe.
			if _, err := io.ReadFull(output, make([]byte, 1)); err != nil {
				t.Fatalf("the command wrote no answer: %v", err)
			}
			if err := command.Process.Signal(syscall.SIGINT); err != nil {
				t.Error(err)
			}
			err = command.Wait()
			if form == nil {
				requireExitCode(t, err, stderr.String(), 130)
			} else {
				requireJSONExit(t, err, "", stderr.String(), 130, "interrupted")
			}
			if !strings.Contains(stderr.String(), id) {
				t.Errorf("stderr = %q, want the ID of the job, which exists", stderr.String())
			}
		})
	}
}

func TestAPipeThatNobodyReadsIsAFailure(t *testing.T) {
	binary := buildBinary(t)
	url := serveCommands(t, revision.Client(), func(w http.ResponseWriter, _ *http.Request) { answerWith(t, w, &tsunev1.ReloadResponse{}) })
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	command, _, stderr := personCommand(t, binary, url, "reload", "--json")
	command.Stdout = writer
	err = command.Run()
	requireJSONExit(t, err, "", stderr.String(), 1, "failed")
}

func TestALogEndsWhenTheProgramThatReadsItEnds(t *testing.T) {
	const pages, eventsOfAPage = 40, 128
	var read atomic.Int64
	url := serveCommands(t, revision.Client(), func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api" + tsunev1connect.JobServiceGetJobProcedure:
			answerWith(t, w, &tsunev1.GetJobResponse{
				Job:  &tsunev1.Job{Id: "j_5be2d863b6ca1daf", State: tsunev1.JobState_JOB_STATE_DONE, Group: tsunev1.JobGroup_JOB_GROUP_ENDED},
				Runs: []*tsunev1.Run{{Id: "run_4a7d", State: tsunev1.RunState_RUN_STATE_SUCCEEDED}},
			})
		case "/api" + tsunev1connect.RunServiceListRunEventsProcedure:
			page := &tsunev1.ListRunEventsResponse{}
			first := (read.Add(1) - 1) * eventsOfAPage
			for i := first; i < first+eventsOfAPage && i < pages*eventsOfAPage; i++ {
				page.Events = append(page.Events, &tsunev1.RunEvent{Sequence: i + 1, Type: "process.output", Data: []byte(strings.Repeat("x", 1023) + "\n")})
			}
			page.NextCursor = first + int64(len(page.Events))
			answerWith(t, w, page)
		default:
			http.NotFound(w, r)
		}
	})
	command, _, stderr := personCommand(t, buildBinary(t), url, "job", "log", "j_5be2d863b6ca1daf")
	command.Stdout = nil
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(output, make([]byte, 1024)); err != nil {
		t.Errorf("the first line: %v", err)
	}
	if err := output.Close(); err != nil {
		t.Error(err)
	}
	err = command.Wait()
	requireExitCode(t, err, stderr.String(), 1)
	if got := read.Load(); got > pages/2 {
		t.Errorf("the command read %d of %d pages after its reader ended", got, pages)
	}
}

func TestAnEnvironmentThatIsTooLargeIsAnErrorAsJSONToo(t *testing.T) {
	command, stdout, stderr := personCommand(t, buildBinary(t), "http://127.0.0.1:1", "eval", "start", "--json", "j_1")
	command.Env = append(command.Env, "LARGE="+strings.Repeat("x", 100<<10))
	err := command.Run()
	requireJSONExit(t, err, stdout.String(), stderr.String(), 1, "failed")
}

func TestAStartOfAJobTakesALargeEnvironment(t *testing.T) {
	url := serveCommands(t, revision.Client(), func(w http.ResponseWriter, _ *http.Request) {
		answerWith(t, w, &tsunev1.CreateJobResponse{Created: true, Job: &tsunev1.Job{Id: "j_5be2d863b6ca1daf"}})
	})
	command, stdout, stderr := personCommand(t, buildBinary(t), url, "job", "start", "--repo", "acme/shop", "Fix it", "--json")
	command.Env = append(command.Env, "LARGE="+strings.Repeat("x", 100<<10))
	err := command.Run()
	requireJSONExit(t, err, stdout.String(), stderr.String(), 0, "")
}
