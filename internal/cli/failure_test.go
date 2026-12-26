package cli

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
)

func TestAWrongNameInAGroupIsTheErrorAlsoBeforeAWrongFlag(t *testing.T) {
	for _, args := range [][]string{{"eval", "nosuch", "--json"}, {"token", "nosuch", "--json"}} {
		message := requireError(t, runCommand(t, args...), 2, "usage")
		if !strings.Contains(message, `unknown command "nosuch"`) {
			t.Errorf("tsune %q says %q, want the wrong name", args, message)
		}
	}
}

func TestACommandWithoutJSONKeepsItsExitCode(t *testing.T) {
	stopped := httptest.NewServer(http.NotFoundHandler())
	stopped.Close()
	t.Setenv(tokenEnv, secretToken)
	requireTextError(t, runCommand(t, "forge", "token", "--repo", "owner/repo", "--url", stopped.URL), 2)
}

func TestAnInterruptBeforeTheServerIsAskedHasTheSameExitCode(t *testing.T) {
	clearServerVariables(t)
	clone := newBlamedClone(t)
	clone.commit("one")
	ctx, interrupt := context.WithCancel(t.Context())
	interrupt()
	var stdout, stderr bytes.Buffer

	code := Execute(ctx, []string{"blame", "--json", filepath.Join(clone.directory, "upload.go")}, strings.NewReader(""), &stdout, &stderr, "test")

	requireError(t, commandRun{code, stdout.String(), stderr.String()}, 130, "interrupted")
}

func TestBlameWithNoGitIsNoWrongUse(t *testing.T) {
	clearServerVariables(t)
	clone := newBlamedClone(t)
	clone.commit("one")
	t.Setenv("PATH", t.TempDir())
	call := []string{"blame", filepath.Join(clone.directory, "upload.go")}
	requireTextError(t, runCommand(t, call...), 1)
	if message := requireError(t, runCommand(t, append(call, "--json")...), 1, "failed"); !strings.Contains(message, "git") {
		t.Errorf("message = %q, want the program that is missing", message)
	}
}

func TestAWaitOutlastsAServerOfThisMachineThatStops(t *testing.T) {
	stopped := &failure{kind: notAllowed, err: fmt.Errorf("found no token: %w", errNoControlPlane)}
	if kind, can := canWorkLater(stopped); !can || kind != unreachable {
		t.Errorf("kind = %v, can work later = %v; want unreachable and true", kind, can)
	}
}

func TestAWaitAsksAgainAfterEachErrorWithExitCode5(t *testing.T) {
	before := evalPollInterval
	evalPollInterval = 0
	t.Cleanup(func() { evalPollInterval = before })
	var looks atomic.Int32
	server := serveAnswers(t, nil, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api"+tsunev1connect.EvalServiceGetEvalProcedure {
			t.Errorf("the command called %s", r.URL.Path)
		}
		switch looks.Add(1) {
		case 1:
			writeMessage(t, w, evalWith(tsunev1.JobState_JOB_STATE_RUNNING))
		case 2:
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>Restarting</html>"))
		default:
			writeMessage(t, w, evalWith(tsunev1.JobState_JOB_STATE_PR_READY))
		}
	})

	got := runCommand(t, "eval", "report", "--wait", "--url", server.URL, "--token", secretToken, "9c1e")

	if got.code != 0 || looks.Load() != 3 || strings.Count(got.stderr, "asking again") != 1 {
		t.Errorf("got %+v after %d looks, want an answer after 3", got, looks.Load())
	}
}

func TestAnAddressIsShownWithoutWhoSignsIn(t *testing.T) {
	for target, want := range map[string]string{
		"http://127.0.0.1:4321":              "http://127.0.0.1:4321",
		"https://ana:hunter2@example.com/t":  "https://example.com/t",
		"https://example.com/ana@home":       "https://example.com/ana@home",
		"http://ana:hun@ter2@127.0.0.1:port": "http://127.0.0.1:port",
		"ana:hunter2@example.com":            "example.com",
		"example.com":                        "example.com",
	} {
		if shown := withoutPassword(target); shown != want {
			t.Errorf("%s is shown as %s, want %s", target, shown, want)
		}
	}
}

func TestAConfigFlagThatNamesNoFileIsWrongUse(t *testing.T) {
	cases := commandCases(t)
	folder := t.TempDir()
	server := serveAnswers(t, nil, http.NotFound)
	for name, call := range cases {
		for config, want := range map[string]string{"": "--config is empty", folder: configFlag(filepath.Join(folder, "config.yaml"))} {
			t.Run(name+" --config="+config, func(t *testing.T) {
				args := call.at(server.URL, "--config", config)
				requireTextError(t, runCommand(t, args...), 2)
				if message := requireError(t, runCommand(t, append(args, "--json")...), 2, "usage"); !strings.Contains(message, want) {
					t.Errorf("message = %q, want %q in it", message, want)
				}
			})
		}
	}
	if calls := server.seen(); len(calls) != 0 {
		t.Errorf("the server got %+v, want nothing", calls)
	}
}

func TestAFolderOfTsuneThatACommandCannotUseIsWrongUse(t *testing.T) {
	calls := [][]string{{"reload"}, {"eval", "report", "9c1e"}, {"eval", "start", "--dry-run"}, {"setup", "show"}, {"setup", "diff"}, {"setup", "check"}}
	require := func(t *testing.T, args []string, want string) {
		requireTextError(t, runCommand(t, args...), 2)
		if message := requireError(t, runCommand(t, append(args, "--json")...), 2, "usage"); !strings.Contains(message, want) {
			t.Errorf("tsune %q says %q, want %q in it", args, message, want)
		}
	}
	t.Run("a broken link", func(t *testing.T) {
		folder := newMachine(t)
		if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), folder); err != nil {
			t.Fatal(err)
		}
		for _, args := range calls {
			require(t, args, folder)
		}
	})
	t.Run("no home", func(t *testing.T) {
		newMachine(t)
		t.Setenv("HOME", "")
		for _, args := range calls {
			require(t, args, "HOME")
		}
	})
	t.Run("a broken link to the settings", func(t *testing.T) {
		configPath := filepath.Join(personFolder(t), "config.yaml")
		if err := os.Symlink(filepath.Join(t.TempDir(), "gone.yaml"), configPath); err != nil {
			t.Fatal(err)
		}
		for _, args := range calls[2:] {
			require(t, args, configPath)
		}
	})
}

func TestANamedConfigThatDoesNotExistIsWrongUse(t *testing.T) {
	clearServerVariables(t)
	folder := t.TempDir()
	missing, broken := filepath.Join(folder, "confg.yaml"), filepath.Join(folder, "link.yaml")
	if err := os.Symlink(filepath.Join(folder, "gone.yaml"), broken); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"reload"}, {"eval", "report", "9c1e"}, {"eval", "compare", "9c1e", "4b7d"}, {"eval", "start", "--dry-run"}, {"setup", "show"}, {"setup", "check"}} {
		for _, config := range []string{missing, broken} {
			t.Run(strings.Join(args, " ")+" "+filepath.Base(config), func(t *testing.T) {
				call := append(slices.Clone(args), "--config", config)
				requireTextError(t, runCommand(t, call...), 2)
				message := requireError(t, runCommand(t, append(call, "--json")...), 2, "usage")
				if !strings.Contains(message, config) || strings.Contains(message, "tsune start") {
					t.Errorf("message = %q, want %s in it and no advice to start a server", message, config)
				}
			})
		}
	}
}

func TestAnErrorAsJSONKeepsTheConfigOfTheCall(t *testing.T) {
	clearServerVariables(t)
	refuses := serveAnswers(t, nil, refuseWith(connect.CodeUnauthenticated, "invalid token"))
	for name, test := range map[string]struct {
		url, token string
		exit       int
		kind       string
	}{
		"no server":            {"", "", 5, "unreachable"},
		"no file of the token": {refuses.URL, "", 6, "not_allowed"},
		"a refused token":      {refuses.URL, secretToken, 6, "not_allowed"},
	} {
		t.Run(name, func(t *testing.T) {
			configPath := writeStateFiles(t, test.url, test.token)
			message := requireError(t, runCommand(t, "reload", "--json", "--config", configPath), test.exit, test.kind)
			if want := "tsune start" + configFlag(configPath); !strings.Contains(message, want) {
				t.Errorf("message = %q, want %q in it", message, want)
			}
		})
	}
}

func TestACommandWithJSONMakesNoFolderAndNoDatabase(t *testing.T) {
	cases := commandCases(t)
	folder := newMachine(t)
	for name, call := range cases {
		server := serveAnswers(t, call.answers, http.NotFound)
		args := call.args
		if call.answers == nil {
			args = args[:2]
		}
		got := runCommand(t, commandCase{args: args, answers: call.answers}.at(server.URL, "--json")...)
		if got.code != 0 || got.stderr != "" {
			t.Errorf("tsune %s: got %+v, want an answer and no note", name, got)
		}
		wantAbsent(t, folder)
	}
}
