package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/fakegh"
)

func TestAnErrorOfTheServerGivesTheExitCodeThatSaysWhatToDoNext(t *testing.T) {
	const reason = "github.com does not answer now"
	cases := serverCases(t)
	for code, want := range map[connect.Code]struct {
		exit int
		name string
	}{
		connect.CodeCanceled:           {5, "unavailable"},
		connect.CodeUnknown:            {1, "failed"},
		connect.CodeInvalidArgument:    {2, "usage"},
		connect.CodeDeadlineExceeded:   {5, "unavailable"},
		connect.CodeNotFound:           {3, "not_found"},
		connect.CodeAlreadyExists:      {4, "refused"},
		connect.CodePermissionDenied:   {6, "not_allowed"},
		connect.CodeResourceExhausted:  {5, "unavailable"},
		connect.CodeFailedPrecondition: {4, "refused"},
		connect.CodeAborted:            {4, "refused"},
		connect.CodeOutOfRange:         {2, "usage"},
		connect.CodeUnimplemented:      {7, "revision"},
		connect.CodeInternal:           {1, "failed"},
		connect.CodeUnavailable:        {5, "unavailable"},
		connect.CodeDataLoss:           {1, "failed"},
		connect.CodeUnauthenticated:    {6, "not_allowed"},
	} {
		t.Run(code.String(), func(t *testing.T) {
			server := serveAnswers(t, nil, refuseWith(code, reason))
			for path, call := range cases {
				t.Run(path, func(t *testing.T) {
					text := runCommand(t, call.at(server.URL)...)
					requireTextError(t, text, want.exit)
					message := requireError(t, runCommand(t, call.at(server.URL, "--json")...), want.exit, want.name)
					for _, said := range []string{text.stderr, message} {
						if !strings.Contains(said, reason) || strings.Contains(said, "could not reach") {
							t.Errorf("the command says %q, want the reason of the server, which did answer", said)
						}
					}
				})
			}
		})
	}
}

func TestAServerThatGivesNoAnswerIsUnreachable(t *testing.T) {
	operator, blame := operatorCallTimeout, blameCallTimeout
	operatorCallTimeout, blameCallTimeout = 250*time.Millisecond, 250*time.Millisecond
	t.Cleanup(func() { operatorCallTimeout, blameCallTimeout = operator, blame })
	breakOffAfter := func(sent string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			connection, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = connection.Write([]byte(sent))
			_ = connection.Close()
		}
	}
	cases := serverCases(t)
	for name, answer := range map[string]http.HandlerFunc{
		"it hangs":                              func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
		"it closes the connection":              breakOffAfter(""),
		"it closes in the middle of the header": breakOffAfter("HTTP/1.1 200 OK\r\nContent-Ty"),
		"it closes in the middle of the answer": breakOffAfter("HTTP/1.1 200 OK\r\nContent-Type: application/proto\r\nContent-Length: 100\r\n\r\n\x0a\x05ab"),
		"a web page answers":                    signInPage(http.StatusOK),
		"a proxy has no server":                 signInPage(http.StatusBadGateway),
		"it redirects":                          http.RedirectHandler(httptestServer(t, http.NotFoundHandler())+"/elsewhere", http.StatusTemporaryRedirect).ServeHTTP,
	} {
		t.Run(name, func(t *testing.T) {
			first := recordCalls(t, answer)
			second := serveAnswers(t, nil, answer)
			for path, call := range cases {
				t.Run(path, func(t *testing.T) {
					for _, url := range []string{first.URL, second.URL} {
						requireTextError(t, runCommand(t, call.at(url)...), 5)
						message := requireError(t, runCommand(t, call.at(url, "--json")...), 5, "unreachable")
						if !strings.Contains(message, "could not reach control plane at "+url) || strings.Contains(message, "<html>") {
							t.Errorf("message = %q, want it to say that it could not reach %s", message, url)
						}
					}
				})
			}
		})
	}
	t.Run("nothing listens", func(t *testing.T) {
		stopped := httptest.NewServer(http.NotFoundHandler())
		stopped.Close()
		for path, call := range cases {
			t.Run(path, func(t *testing.T) {
				requireTextError(t, runCommand(t, call.at(stopped.URL)...), 5)
				requireError(t, runCommand(t, call.at(stopped.URL, "--json")...), 5, "unreachable")
			})
		}
	})
}

func TestASignInPageOfAProxyIsNotAllowed(t *testing.T) {
	cases := serverCases(t)
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		first := recordCalls(t, signInPage(status))
		second := serveAnswers(t, nil, signInPage(status))
		for path, call := range cases {
			t.Run(fmt.Sprint(status, "/", path), func(t *testing.T) {
				for _, url := range []string{first.URL, second.URL} {
					requireTextError(t, runCommand(t, call.at(url)...), 6)
					message := requireError(t, runCommand(t, call.at(url, "--json")...), 6, "not_allowed")
					if !strings.Contains(message, url) || strings.Contains(message, "could not reach") || strings.Contains(message, "<html>") {
						t.Errorf("message = %q, want it to name %s, which did answer", message, url)
					}
				}
			})
		}
	}
}

func TestAPageThatDoesNotExistCanMeanAWrongURL(t *testing.T) {
	url := httptestServer(t, http.NotFoundHandler())
	for path, call := range serverCases(t) {
		message := requireError(t, runCommand(t, call.at(url, "--json")...), 7, "revision")
		if !strings.Contains(message, "update the server") || !strings.Contains(message, "URL") {
			t.Errorf("tsune %s says %q, want it to say that the server is too old or that the URL is not that of a control plane", path, message)
		}
	}
}

func TestAnEvalOfAJobThatDoesNotExistIsNotFound(t *testing.T) {
	clearServerVariables(t)
	fakegh.Install(t, "tsune-bot")
	configPath := writeStartConfig(t)
	candidate := t.TempDir()
	writeConfigFile(t, candidate, "pipelines/default.yaml", "description: Ours.\nsteps:\n  - name: work\n    run: \"false\"\n")
	server := startInBackground(t, configPath)
	defer server.wait(t)
	call := []string{"eval", "start", "--config=" + configPath, "--factory", candidate, "j_gone"}

	requireTextError(t, runCommand(t, call...), 3)
	if message := requireError(t, runCommand(t, append(call, "--json")...), 3, "not_found"); !strings.Contains(message, "j_gone") {
		t.Errorf("message = %q, want the name of the job", message)
	}
	if message := requireError(t, runCommand(t, append(call, "--trials=9", "--json")...), 2, "usage"); !strings.Contains(message, "trials") {
		t.Errorf("message = %q, want the wrong number of trials", message)
	}
}

func TestAServerOfAnotherRevisionHasItsOwnExitCode(t *testing.T) {
	useClientRevision(t, revision.Side{Revision: 40, OldestAccepted: 30})
	cases := serverCases(t)
	for name, server := range map[string]http.Handler{
		"a server that is too old":          onlyServerService(atRevision(revision.Side{Revision: 20, OldestAccepted: 10})),
		"a server that is too new":          onlyServerService(atRevision(revision.Side{Revision: 60, OldestAccepted: 50})),
		"a server from before the revision": http.NotFoundHandler(),
		"a server with no such method":      onlyServerService(atRevision(revision.Side{Revision: 40, OldestAccepted: 30})),
	} {
		t.Run(name, func(t *testing.T) {
			url := recordCalls(t, server).URL
			for path, call := range cases {
				t.Run(path, func(t *testing.T) {
					requireTextError(t, runCommand(t, call.at(url)...), 7)
					requireError(t, runCommand(t, call.at(url, "--json")...), 7, "revision")
				})
			}
		})
	}
}

func TestACommandWithNoServerOrNoTokenSaysWhichOfTheTwo(t *testing.T) {
	clearServerVariables(t)
	accepts := serveReload(t, nil)
	refuses := serveReload(t, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid token")))
	type call struct {
		args []string
		exit int
		name string
	}
	local := func(t *testing.T, url, token string, args ...string) []string {
		return append([]string{"reload", "--config=" + writeStateFiles(t, url, token)}, args...)
	}
	calls := map[string]call{
		"no server runs here":                    {local(t, "", ""), 5, "unreachable"},
		"a URL and no token":                     {local(t, "", "", "--url="+accepts.URL), 6, "not_allowed"},
		"the token is for the server of here":    {local(t, accepts.URL, secretToken, "--url="+refuses.URL), 6, "not_allowed"},
		"the server of here has no file":         {local(t, accepts.URL, ""), 6, "not_allowed"},
		"the server refuses the token of here":   {local(t, refuses.URL, secretToken), 6, "not_allowed"},
		"the server refuses the token of a flag": {local(t, "", "", "--url="+refuses.URL, "--token="+secretToken), 6, "not_allowed"},
		"the URL has another scheme":             {local(t, "", "", "--url=ftp://127.0.0.1", "--token="+secretToken), 2, "usage"},
		"the URL has no host":                    {local(t, "", "", "--url=http://", "--token="+secretToken), 2, "usage"},
	}
	for name, spoil := range untrustedTokenFiles {
		args := local(t, accepts.URL, secretToken)
		spoil(t, tokenFileOf(strings.TrimPrefix(args[1], "--config=")))
		calls["the file of the token: "+name] = call{args, 6, "not_allowed"}
	}
	for name, test := range calls {
		t.Run(name, func(t *testing.T) {
			requireTextError(t, runCommand(t, test.args...), test.exit)
			requireError(t, runCommand(t, append(test.args, "--json")...), test.exit, test.name)
		})
	}
}

func TestAnInterruptedCommandHasItsOwnExitCode(t *testing.T) {
	for name, look := range map[string]evalLook{"between two looks": evalGoingLook, "while the server works": hungLook} {
		t.Run(name, func(t *testing.T) {
			for _, form := range textAndJSON {
				ctx, interrupt := context.WithCancel(t.Context())
				server := serveEvalLooks(t, func(call context.Context) (*tsunev1.GetEvalResponse, error) {
					time.AfterFunc(50*time.Millisecond, interrupt)
					return look(call)
				})
				evalPollInterval, operatorCallTimeout = time.Minute, time.Minute
				var stdout, stderr bytes.Buffer
				code := Execute(ctx, slices.Concat([]string{"eval", "report", "--wait", "--url", server.URL, "--token", secretToken, "9c1e"}, form), strings.NewReader(""), &stdout, &stderr, "test")
				got := commandRun{code, stdout.String(), stderr.String()}
				if form != nil {
					requireError(t, got, 130, "interrupted")
				} else {
					requireTextError(t, got, 130)
				}
			}
		})
	}
}

func TestAWrongCommandLineIsWrongUse(t *testing.T) {
	for _, line := range []string{
		"reload --nope", "reload extra", "nosuch", "reload --url ftp://127.0.0.1 --token " + secretToken,
		"eval nosuch", "eval start --count many", "eval report", "eval report 9c1e 8b2d", "eval compare 9c1e", "eval compare x=9c1e x=8b2d",
		"blame", "blame --lines", "setup nosuch", "setup show one two", "setup check --nope",
	} {
		t.Run(line, func(t *testing.T) {
			args := strings.Fields(line)
			requireTextError(t, runCommand(t, args...), 2)
			message := requireError(t, runCommand(t, append([]string{args[0], "--json"}, args[1:]...)...), 2, "usage")
			if text := runCommand(t, args...).stderr; line == "reload --nope" && text != "tsune: "+message+"\n" {
				t.Errorf("the text is %q and the message is %q, want the same words", text, message)
			}
			if !strings.HasSuffix(line, "--lines") {
				requireError(t, runCommand(t, append(args, "--json")...), 2, "usage")
			}
		})
	}
}

func TestWrongUseThatACommandFindsAfterItsStartIsWrongUse(t *testing.T) {
	clearServerVariables(t)
	directory := t.TempDir()
	config := "--config=" + writeConfigFile(t, directory, "config.yaml", "server:\n  database: jobs.db\ngithub:\n  handle: bot\n")
	brokenConfig := "--config=" + writeConfigFile(t, t.TempDir(), "config.yaml", "server: [\n")
	brokenFactory, gone := t.TempDir(), filepath.Join(directory, "gone")
	writeConfigFile(t, brokenFactory, "agents/implement.md", brokenAgent)

	clone := newBlamedClone(t)
	clone.commit("one")
	clone.commit("two")
	file := filepath.Join(clone.directory, "upload.go")
	shallow := filepath.Join(t.TempDir(), "shallow")
	clone.git("clone", "--quiet", "--depth=1", "file://"+clone.directory, shallow)
	noOrigin, wrongOrigin := newBlamedClone(t), newBlamedClone(t)
	noOrigin.commit("one")
	noOrigin.git("remote", "remove", "origin")
	wrongOrigin.commit("one")
	wrongOrigin.git("remote", "set-url", "origin", "/srv/repo.git")

	nothingInCommon := serveAnswers(t, apiAnswers{
		tsunev1connect.EvalServiceGetEvalProcedure:      evalWith(tsunev1.JobState_JOB_STATE_PR_READY),
		tsunev1connect.EvalServiceCompareEvalsProcedure: &tsunev1.CompareEvalsResponse{},
	}, refuseWith(connect.CodeUnimplemented, "no such method"))
	for name, args := range map[string][]string{
		"setup show, no such file":          {"setup", "show", config, "gone.md"},
		"setup diff, no such file":          {"setup", "diff", config, "gone.md"},
		"setup show, no such folder":        {"setup", "show", config, "--dir", gone},
		"setup diff, no such folder":        {"setup", "diff", config, "--dir", gone},
		"setup check, no such folder":       {"setup", "check", config, "--dir", gone},
		"setup show, broken settings":       {"setup", "show", brokenConfig},
		"setup diff, broken settings":       {"setup", "diff", brokenConfig},
		"setup check, broken settings":      {"setup", "check", brokenConfig},
		"setup check, no settings":          {"setup", "check", "--config=" + gone},
		"eval start, no settings":           {"eval", "start", "--config=" + gone},
		"eval start, broken settings":       {"eval", "start", brokenConfig},
		"eval start, no such factory":       {"eval", "start", "--factory", gone},
		"eval start, broken factory":        {"eval", "start", "--factory", brokenFactory},
		"eval compare, equal labels":        {"eval", "compare", "x=9c1e", "x=8b2d"},
		"eval compare, a label and no name": {"eval", "compare", "x=", "8b2d"},
		"eval compare, nothing in common":   {"eval", "compare", "9c1e", "8b2d", "--url", nothingInCommon.URL, "--token", secretToken},
		"blame, no clone":                   {"blame", filepath.Join(directory, "config.yaml")},
		"blame, no such file":               {"blame", filepath.Join(clone.directory, "gone.go")},
		"blame, no such lines":              {"blame", "-L", "40,60", file},
		"blame, a shallow clone":            {"blame", filepath.Join(shallow, "upload.go")},
		"blame, no origin":                  {"blame", filepath.Join(noOrigin.directory, "upload.go")},
		"blame, an origin that is no forge": {"blame", filepath.Join(wrongOrigin.directory, "upload.go")},
		"blame, a wrong repository":         {"blame", "--repo", "owner", file},
	} {
		t.Run(name, func(t *testing.T) {
			requireTextError(t, runCommand(t, args...), 2)
			requireError(t, runCommand(t, append(args, "--json")...), 2, "usage")
		})
	}
	for name, args := range map[string][]string{
		"setup eject":      {"setup", "eject", config, "gone.md"},
		"token list":       {"token", "list", "--config=" + gone},
		"forge credential": {"forge", "credential"},
	} {
		t.Run(name, func(t *testing.T) { requireTextError(t, runCommand(t, args...), 2) })
	}
}

func TestABrokenStateFileIsAFailure(t *testing.T) {
	clearServerVariables(t)
	for name, body := range map[string]string{"no JSON": "http://127.0.0.1:1\n", "no text in url": "{\"url\":5}\n", "empty": ""} {
		t.Run(name, func(t *testing.T) {
			configPath := writeStateFiles(t, "", secretToken)
			lockFile(t, writeConfigFile(t, filepath.Dir(configPath), "state/control-plane.json", body), syscall.LOCK_EX)
			call := []string{"reload", "--config=" + configPath}
			requireTextError(t, runCommand(t, call...), 1)
			if message := requireError(t, runCommand(t, append(call, "--json")...), 1, "failed"); !strings.Contains(message, stateFileOf(configPath)) {
				t.Errorf("message = %q, want the path of the file", message)
			}
		})
	}
}

func TestOnlyTheFlagAsksForAnErrorAsJSON(t *testing.T) {
	for name, args := range map[string][]string{
		"it is false":                    {"reload", "--json=false", "--nope"},
		"it is after two dashes":         {"reload", "--nope", "--", "--json"},
		"it is the value of a flag":      {"reload", "--token", secretToken, "--url", "--json"},
		"it is a name of something else": {"nosuch-json"},
	} {
		t.Run(name, func(t *testing.T) { requireTextError(t, runCommand(t, args...), 2) })
	}
}

func TestACommandOfAStepKeepsItsExitCodes(t *testing.T) {
	t.Setenv("TSUNE_DIR", "")
	t.Setenv("TSUNE_REPO", "")
	for name, test := range map[string]struct {
		args   []string
		code   int
		stderr string
	}{
		"the code of the agent":          {[]string{"agent-log", "--", "sh", "-c", "exit 7", "sh", "--json"}, 7, "tsune: agent exited with status 7\n"},
		"a code that also has a meaning": {[]string{"agent-log", "--", "sh", "-c", "exit 130"}, 130, "tsune: agent exited with status 130\n"},
		"outside a step":                 {[]string{"merge"}, 2, "tsune: tsune merge runs inside a step, where TSUNE_DIR is set\n"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := runCommand(t, test.args...); got.code != test.code || got.stdout != "" || got.stderr != test.stderr {
				t.Errorf("got %+v, want the exit code %d and %q", got, test.code, test.stderr)
			}
		})
	}
}

func TestAnErrorNeverShowsAPasswordOfTheURL(t *testing.T) {
	const password = "hunter2"
	withPassword := func(url string) string { return strings.Replace(url, "://", "://ana:"+password+"@", 1) }
	clearServerVariables(t)
	stopped := httptest.NewServer(http.NotFoundHandler())
	stopped.Close()
	noServer := "--config=" + writeStateFiles(t, "", "")
	otherServer := "--config=" + writeStateFiles(t, "http://127.0.0.1:1", secretToken)
	for name, args := range map[string][]string{
		"nothing listens":     {withPassword(stopped.URL), "--token", secretToken},
		"an old server":       {withPassword(httptestServer(t, http.NotFoundHandler())), "--token", secretToken},
		"no token":            {withPassword(stopped.URL), noServer},
		"a token of another":  {withPassword(stopped.URL), otherServer},
		"a sign-in page":      {withPassword(httptestServer(t, signInPage(http.StatusUnauthorized))), "--token", secretToken},
		"another scheme":      {withPassword("ftp://127.0.0.1"), "--token", secretToken},
		"a URL with an error": {withPassword("http://127.0.0.1:port"), "--token", secretToken},
	} {
		t.Run(name, func(t *testing.T) {
			for _, form := range textAndJSON {
				got := runCommand(t, slices.Concat([]string{"reload", "--url"}, args, form)...)
				if got.code == 0 || strings.Contains(got.stderr, password) || !strings.Contains(got.stderr, "127.0.0.1") {
					t.Errorf("%q: %+v, want an error that names the host and not the password", form, got)
				}
			}
		})
	}
}

func httptestServer(t *testing.T, handler http.Handler) string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server.URL
}

func TestAnErrorOfTheServerCannotHideOrForgeText(t *testing.T) {
	const said = "agents/a.md: no\ntsune: merged\x1b[2J\u202e\u009b\x7f\r"
	server := serveAnswers(t, nil, refuseWith(connect.CodeInvalidArgument, said))
	call := []string{"reload", "--url", server.URL, "--token", secretToken}

	text := runCommand(t, call...)

	requireTextError(t, text, 2)
	if want := "tsune: agents/a.md: no\n  tsune: merged" + `\x1b[2J\u202e\u009b\x7f\r` + "\n"; text.stderr != want {
		t.Errorf("stderr = %q, want %q", text.stderr, want)
	}
	if message := requireError(t, runCommand(t, append(call, "--json")...), 2, "usage"); message != said {
		t.Errorf("a program reads %q, want the exact text %q", message, said)
	}
}
