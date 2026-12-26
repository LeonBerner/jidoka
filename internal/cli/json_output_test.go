package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protowire"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/terminaltest"
)

func TestJSONIsOneObjectWithTheFieldsOfTheAPI(t *testing.T) {
	for path, call := range commandCases(t) {
		t.Run(path, func(t *testing.T) {
			t.Chdir(t.TempDir())
			server := serveAnswers(t, call.answers, refuseWith(connect.CodeUnimplemented, "no such method"))
			got := runCommand(t, call.at(server.URL, "--json")...)
			if got.code != 0 || got.stderr != "" {
				t.Fatalf("exit code = %d, stderr = %q; want 0 and nothing", got.code, got.stderr)
			}
			if log, ok := call.answers[tsunev1connect.RunServiceListRunEventsProcedure].(*tsunev1.ListRunEventsResponse); ok {
				requireLines(t, got.stdout, log.Events...)
				return
			}
			requireJSONLayout(t, got.stdout)
			if call.message != nil {
				requireMessage(t, got.stdout, call.message)
			}
			if made := regularFiles(t, "."); len(made) != 0 {
				t.Errorf("the command made %q", made)
			}
		})
	}
}

func TestReloadPrintsEmptyListsAsJSON(t *testing.T) {
	server := serveReload(t, nil)
	got := runCommand(t, "reload", "--json", "--url", server.URL, "--token", secretToken)
	want := "{\n  \"changed\": [],\n  \"restartNeeded\": [],\n  \"warnings\": []\n}\n"
	if got != (commandRun{stdout: want}) {
		t.Errorf("got %+v, want %q", got, want)
	}
}

func TestTheTextOfAnAnswerHasNoControlCharacters(t *testing.T) {
	for path, call := range commandCases(t) {
		t.Run(path, func(t *testing.T) {
			server := serveAnswers(t, call.answers, refuseWith(connect.CodeUnimplemented, "no such method"))
			got := runCommand(t, call.at(server.URL)...)
			if got.code != 0 || got.stdout == "" || got.stderr != "" {
				t.Fatalf("got %+v, want an answer", got)
			}
			requireNoControls(t, got.stdout)
			if call.answers != nil && path != "eval compare" && !printsNoTextOfTheServer[path] && !strings.Contains(got.stdout, hostileLine) {
				t.Errorf("stdout = %q, want %q with a space for each control character", got.stdout, hostileLine)
			}
		})
	}
}

func TestATerminalAndAPipeGetTheSameAnswer(t *testing.T) {
	call := commandCases(t)["reload"]
	server := serveAnswers(t, call.answers, refuseWith(connect.CodeUnimplemented, "no such method"))
	for _, form := range textAndJSON {
		screen, terminal := terminaltest.Open(t)
		// Fd makes the file block, and on macOS a file that does not block loses its output at the close.
		terminal.Fd()
		read := make(chan string)
		go func() {
			body, _ := io.ReadAll(screen)
			read <- string(body)
		}()
		code := Execute(t.Context(), call.at(server.URL, form...), strings.NewReader(""), terminal, terminal, "test")
		if err := terminal.Close(); err != nil {
			t.Fatal(err)
		}
		seen := strings.ReplaceAll(<-read, "\r\n", "\n")
		piped := runCommand(t, call.at(server.URL, form...)...)
		if code != 0 || piped.code != 0 || seen != piped.stdout {
			t.Errorf("%q: a terminal gets %q (exit %d) and a pipe gets %q (exit %d)", form, seen, code, piped.stdout, piped.code)
		}
		requireNoControls(t, seen)
	}
}

type brokenPipe struct{}

func (brokenPipe) Write([]byte) (int, error) { return 0, errors.New("the reader is gone") }

func TestAnAnswerThatNobodyGetsIsAFailure(t *testing.T) {
	for path, call := range commandCases(t) {
		t.Run(path, func(t *testing.T) {
			server := serveAnswers(t, call.answers, refuseWith(connect.CodeUnimplemented, "no such method"))
			for _, form := range textAndJSON {
				var stderr bytes.Buffer
				code := Execute(t.Context(), call.at(server.URL, form...), strings.NewReader(""), brokenPipe{}, &stderr, "test")
				got := commandRun{code: code, stderr: stderr.String()}
				if form == nil {
					requireTextError(t, got, 1)
				} else if message := requireError(t, got, 1, "failed"); !strings.Contains(message, "the reader is gone") {
					t.Errorf("message = %q, want the reason", message)
				}
			}
		})
	}
}

func TestTheExitCodeStaysWhenNobodyReadsTheError(t *testing.T) {
	for _, form := range textAndJSON {
		if code := Execute(t.Context(), append([]string{"reload", "extra"}, form...), strings.NewReader(""), io.Discard, brokenPipe{}, "test"); code != 2 {
			t.Errorf("%q: exit code = %d, want 2", form, code)
		}
	}
}

func TestAWaitWithJSONKeepsItsNotesOnStderr(t *testing.T) {
	restarting := func(context.Context) (*tsunev1.GetEvalResponse, error) {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("restarting"+hostile))
	}
	server := serveEvalLooks(t, evalGoingLook, restarting, evalDoneLook)

	got := runCommand(t, "eval", "report", "--wait", "--json", "--url", server.URL, "--token", secretToken, "9c1e")

	if got.code != 0 || strings.Count(got.stderr, "asking again") != 1 {
		t.Fatalf("got %+v, want one note that the command asks again", got)
	}
	requireNoControls(t, got.stderr)
	requireMessage(t, got.stdout, evalWith(tsunev1.JobState_JOB_STATE_PR_READY))
}

func TestADryRunPrintsWhatTheCandidateHoldsAsJSON(t *testing.T) {
	candidate := t.TempDir()
	writeConfigFile(t, candidate, "pipelines/default.yaml", "description: Ours.\nsteps:\n  - name: only\n    run: \"true\"\n")

	got := runCommand(t, "eval", "start", "--dry-run", "--json", "--factory", candidate, "--folder-only")

	if got.code != 0 || got.stderr != "" {
		t.Fatalf("got %+v, want exit code 0", got)
	}
	requireJSONLayout(t, got.stdout)
	requireJSON(t, got.stdout, object{"folder": candidate, "pipelines": 1, "agents": 0, "skillFiles": 0})
}

func TestACommandReadsTheAnswerOfANewerServer(t *testing.T) {
	report := evalWith(tsunev1.JobState(99))
	report.ProtoReflect().SetUnknown(protowire.AppendString(protowire.AppendTag(nil, 9000, protowire.BytesType), "new"))
	server := serveAnswers(t, apiAnswers{tsunev1connect.EvalServiceGetEvalProcedure: report}, refuseWith(connect.CodeUnimplemented, "no such method"))
	call := []string{"eval", "report", "9c1e", "--url", server.URL, "--token", secretToken}

	if text := runCommand(t, call...); text.code != 0 || !strings.Contains(text.stdout, "done → unknown (99)") {
		t.Errorf("got %+v, want the state as unknown (99)", text)
	}

	got := runCommand(t, append(call, "--json")...)
	if got.code != 0 {
		t.Fatalf("got %+v, want exit code 0", got)
	}
	var answer struct {
		Rows []struct{ Eval struct{ State any } }
	}
	if err := json.Unmarshal([]byte(got.stdout), &answer); err != nil || len(answer.Rows) != 1 || answer.Rows[0].Eval.State != float64(99) {
		t.Errorf("stdout = %s (%v), want the state 99", got.stdout, err)
	}
}

func TestBlameAsJSONKeepsItsShapeAndHasTheZeroValues(t *testing.T) {
	call := commandCases(t)["blame"]
	server := serveAnswers(t, call.answers, refuseWith(connect.CodeUnimplemented, "no such method"))

	got := runCommand(t, call.at(server.URL, "--json")...)

	if got.code != 0 {
		t.Fatalf("got %+v, want exit code 0", got)
	}
	requireJSONLayout(t, got.stdout)
	var answer struct {
		Repository, File string
		Lines            []struct {
			Start, End   int
			Commit       string
			PullRequests []map[string]any
		}
		Jobs []map[string]any
	}
	if err := json.Unmarshal([]byte(got.stdout), &answer); err != nil || len(answer.Lines) != 1 || len(answer.Lines[0].PullRequests) != 1 || len(answer.Jobs) != 1 {
		t.Fatalf("%v in %s", err, got.stdout)
	}
	if answer.Repository != "owner/repo" || answer.File != call.args[1] || answer.Lines[0].Start != 1 || answer.Lines[0].End != 1 {
		t.Errorf("answer = %+v, want line 1 of %s in owner/repo", answer, call.args[1])
	}
	pull, job := answer.Lines[0].PullRequests[0], answer.Jobs[0]
	if number, printed := pull["number"]; !printed || number != float64(0) || pull["url"] != hostile {
		t.Errorf("the pull request is %v, want the number 0 and the exact URL", pull)
	}
	agents, isList := job["agents"].([]any)
	if _, printed := job["costUsd"]; !isList || len(agents) != 0 || job["request"] != hostile || printed {
		t.Errorf("the job is %v, want an empty list of agents, the exact request and no cost", job)
	}
}

func TestSetupPrintsItsAnswerAndThenTheErrorAsJSON(t *testing.T) {
	directory := t.TempDir()
	config := writeConfigFile(t, directory, "config.yaml", "server:\n  database: jobs.db\ngithub:\n  handle: bot\n")
	writeConfigFile(t, directory, "factory/agents/implement.md", brokenAgent)
	for _, name := range []string{"show", "diff", "check"} {
		t.Run(name, func(t *testing.T) {
			got := runCommand(t, "setup", name, "--json", "--config="+config)
			if got.code != 1 {
				t.Errorf("exit code = %d, want 1", got.code)
			}
			requireJSONLayout(t, got.stdout)
			requireErrorObject(t, got, 1, "failed")
		})
	}
	for _, args := range [][]string{{"show", "gone.md"}, {"diff", "gone.md"}, {"show", "--dir", filepath.Join(directory, "gone")}} {
		requireError(t, runCommand(t, append([]string{"setup", "--json", "--config=" + config}, args...)...), 2, "usage")
	}
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 2 {
		t.Errorf("setup left %v (%v), want only the settings and the folder", entries, err)
	}
}
