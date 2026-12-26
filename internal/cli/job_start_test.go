package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/identity"
)

type startsPlane struct {
	tsunev1connect.UnimplementedJobServiceHandler
	tsunev1connect.UnimplementedSetupServiceHandler
	connected []string
	afterwork func(w http.ResponseWriter, r *http.Request) bool
	refusal   error

	mu        sync.Mutex
	requests  []*tsunev1.CreateJobRequest
	jobsByKey map[string]*tsunev1.Job
	byIssue   map[int32]*tsunev1.Job
}

func (p *startsPlane) serve(t *testing.T) *recordingServer {
	t.Helper()
	p.jobsByKey, p.byIssue = map[string]*tsunev1.Job{}, map[int32]*tsunev1.Job{}
	if p.connected == nil {
		p.connected = []string{"owner/repo"}
	}
	mux := onlyServerService(atRevision(clientRevision))
	limit := connect.WithReadMaxBytes(maxCall)
	jobs, jobHandler := tsunev1connect.NewJobServiceHandler(p, limit)
	setup, setupHandler := tsunev1connect.NewSetupServiceHandler(p, limit)
	mux.Handle("/api"+jobs, http.StripPrefix("/api", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.afterwork == nil {
			jobHandler.ServeHTTP(w, r)
			return
		}
		loseAnswer(jobHandler, p.afterwork)(w, r)
	})))
	mux.Handle("/api"+setup, http.StripPrefix("/api", setupHandler))
	return recordCalls(t, mux)
}

func (p *startsPlane) CreateJob(_ context.Context, request *connect.Request[tsunev1.CreateJobRequest]) (*connect.Response[tsunev1.CreateJobResponse], error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	msg := request.Msg
	p.requests = append(p.requests, msg)
	invalid := func(format string, args ...any) error {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid request: "+format, args...))
	}
	if p.refusal != nil {
		return nil, p.refusal
	}
	if msg.Key == "" || len(msg.Key) > 200 {
		return nil, invalid("key is required and at most 200 bytes")
	}
	if job, known := p.jobsByKey[msg.Key]; known {
		return connect.NewResponse(&tsunev1.CreateJobResponse{Job: job}), nil
	}
	if job, active := p.byIssue[msg.GetIssueNumber()]; active {
		return connect.NewResponse(&tsunev1.CreateJobResponse{Job: job}), nil
	}
	if !slices.Contains(p.connected, msg.Repository) {
		return nil, invalid("repository %q is not connected", msg.Repository)
	}
	if msg.Pipeline == "gone" {
		return nil, invalid("pipeline %q does not exist", msg.Pipeline)
	}
	prompt := strings.TrimSpace(msg.GetPrompt())
	if prompt == "" && msg.GetIssueNumber() <= 0 {
		return nil, invalid("prompt is required")
	}
	first, _, _ := strings.Cut(prompt, "\n")
	job := &tsunev1.Job{
		Id: fmt.Sprintf("j_%016x", 0xabc0+len(p.jobsByKey)), Title: cmp.Or(msg.Title, first, fmt.Sprintf("The title of issue %d", msg.GetIssueNumber())),
		State: stateQueued, Group: inWorking, Repository: msg.Repository,
	}
	p.jobsByKey[msg.Key] = job
	if msg.GetIssueNumber() > 0 {
		p.byIssue[msg.GetIssueNumber()] = job
	}
	return connect.NewResponse(&tsunev1.CreateJobResponse{Job: job, Created: true}), nil
}

func (p *startsPlane) asked() []*tsunev1.CreateJobRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.requests)
}

func (p *startsPlane) byKey() map[string]*tsunev1.Job {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.jobsByKey)
}

func (p *startsPlane) ListRepositories(context.Context, *connect.Request[tsunev1.ListRepositoriesRequest]) (*connect.Response[tsunev1.ListRepositoriesResponse], error) {
	return connect.NewResponse(&tsunev1.ListRepositoriesResponse{Repositories: p.connected}), nil
}

func (p *startsPlane) one(t *testing.T) *tsunev1.CreateJobRequest {
	t.Helper()
	if len(p.asked()) != 1 {
		t.Fatalf("the server got %d requests to start a job, want 1", len(p.asked()))
	}
	return p.asked()[0]
}

func (p *startsPlane) requireNoJob(t *testing.T) {
	t.Helper()
	if len(p.byKey()) != 0 {
		t.Errorf("the server started %v, want no job", p.byKey())
	}
}

func runStart(t *testing.T, url string, stdin io.Reader, args ...string) commandRun {
	t.Helper()
	return runWithInput(t, stdin, slices.Concat([]string{"job", "start", "--url", url, "--token", secretToken}, args)...)
}

func prompt(text string) *tsunev1.CreateJobRequest_Prompt {
	return &tsunev1.CreateJobRequest_Prompt{Prompt: text}
}

func TestStartSendsWhatAPersonGaveAndDecidesNothingElse(t *testing.T) {
	inRepo := []string{"--repo", "owner/repo"}
	for name, test := range map[string]struct {
		stdin string
		args  []string
		want  *tsunev1.CreateJobRequest
	}{
		"an argument":            {"", []string{"Fix the toast"}, &tsunev1.CreateJobRequest{Work: prompt("Fix the toast")}},
		"stdin":                  {textLikeACommand, []string{"-"}, &tsunev1.CreateJobRequest{Work: prompt(textLikeACommand)}},
		"a file":                 {"", []string{"--file", writeText(t, textLikeACommand)}, &tsunev1.CreateJobRequest{Work: prompt(textLikeACommand)}},
		"an argument after --":   {"", []string{"--", "--yes, use a flag"}, &tsunev1.CreateJobRequest{Work: prompt("--yes, use a flag")}},
		"an argument with lines": {"", []string{"Fix the toast\n\n--repo evil/other"}, &tsunev1.CreateJobRequest{Work: prompt("Fix the toast\n\n--repo evil/other")}},
		"an issue":               {"", []string{"--issue", "12"}, &tsunev1.CreateJobRequest{Work: &tsunev1.CreateJobRequest_IssueNumber{IssueNumber: 12}}},
		"each flag": {"", []string{"Fix it", "--pipeline", "docs", "--base", "next", "--title", "A title", "--input", "level=a,b=c", "--input", "note= x\ny ", "--input", "empty=", "--runs-on", "gpu", "--runs-on", "linux"},
			&tsunev1.CreateJobRequest{Work: prompt("Fix it"), Pipeline: "docs", BaseBranch: "next", Title: "A title", Inputs: map[string]string{"level": "a,b=c", "note": " x\ny ", "empty": ""}, RunsOn: []string{"gpu", "linux"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			plane := &startsPlane{}
			stdin := io.Reader(unreadInput{t})
			if test.stdin != "" {
				stdin = strings.NewReader(test.stdin)
			}

			got := runStart(t, plane.serve(t).URL, stdin, append(inRepo, test.args...)...)

			if got.code != 0 {
				t.Fatalf("got %+v, want a job", got)
			}
			asked := proto.CloneOf(plane.one(t))
			if asked.Key == "" {
				t.Error("the request has no key")
			}
			test.want.Repository, test.want.Key = "owner/repo", asked.Key
			for _, request := range []*tsunev1.CreateJobRequest{asked, test.want} {
				if text, ok := request.Work.(*tsunev1.CreateJobRequest_Prompt); ok {
					text.Prompt = strings.TrimSpace(text.Prompt)
				}
			}
			if !proto.Equal(asked, test.want) {
				t.Errorf("the server gets %v, want %v", asked, test.want)
			}
			if made := regularFiles(t, "."); len(made) != 0 {
				t.Errorf("the command made %q", made)
			}
		})
	}
}

func TestStartNeedsExactlyOneTextAndReadsNoInputThatNobodyNamed(t *testing.T) {
	file := writeText(t, "Fix the toast")
	for name, args := range map[string][]string{
		"nothing":                 {},
		"words with no quotes":    {"Fix", "the", "toast"},
		"an argument and stdin":   {"Fix it", "-"},
		"an argument and a file":  {"Fix it", "--file", file},
		"stdin and a file":        {"-", "--file", file},
		"an argument, an issue":   {"Fix it", "--issue", "12"},
		"stdin and an issue":      {"-", "--issue", "12"},
		"a file and an issue":     {"--file", file, "--issue", "12"},
		"an empty argument":       {""},
		"an argument of spaces":   {" \n\t"},
		"an empty file":           {"--file", writeText(t, " \n")},
		"a file that is not here": {"--file", filepath.Join(t.TempDir(), "gone.md")},
		"a directory":             {"--file", t.TempDir()},
		"no name of a file":       {"--file", ""},
		"the issue 0":             {"--issue", "0"},
		"an issue below 0":        {"--issue", "-3"},
		"an issue that is a word": {"--issue", "twelve"},
	} {
		t.Run(name, func(t *testing.T) {
			plane := &startsPlane{}
			url := plane.serve(t).URL
			for _, form := range textAndJSON {
				got := runStart(t, url, unreadInput{t}, slices.Concat([]string{"--repo", "owner/repo"}, args, form)...)
				if form == nil {
					requireTextError(t, got, 2)
				} else {
					requireError(t, got, 2, "usage")
				}
				switch {
				case name == "nothing":
					requireSays(t, got.stderr, "--file", "--issue", "stdin")
				case name == "words with no quotes":
					requireSays(t, got.stderr, "quotes")
				case strings.HasPrefix(name, "a file that"):
					requireSays(t, got.stderr, "gone.md")
				}
			}
			plane.requireNoJob(t)
		})
	}
	for _, text := range []string{"", " \n"} {
		plane := &startsPlane{}
		requireError(t, runStart(t, plane.serve(t).URL, strings.NewReader(text), "--repo", "owner/repo", "-", "--json"), 2, "usage")
		plane.requireNoJob(t)
	}
}

func TestATextThatTheServerCannotTakeIsWrongUse(t *testing.T) {
	const limit = "1 MiB"
	for name, test := range map[string]struct{ text, says string }{
		"over the limit":            {strings.Repeat("a", maxCall+1), limit},
		"at the limit with the key": {strings.Repeat("a", maxCall), limit},
		"not UTF-8":                 {"Fix the caf\xe9 page", "UTF-8"},
	} {
		t.Run(name, func(t *testing.T) {
			plane := &startsPlane{}
			server := plane.serve(t)
			for _, from := range [][]string{{"-"}, {"--file", writeText(t, test.text)}} {
				got := runStart(t, server.URL, strings.NewReader(test.text), slices.Concat([]string{"--repo", "owner/repo", "--json"}, from)...)
				requireSays(t, requireError(t, got, 2, "usage"), test.says)
				if len(got.stderr) > 2000 {
					t.Errorf("the error has %d bytes, want no copy of the text", len(got.stderr))
				}
			}
			if calls := callsOf(server, tsunev1connect.JobServiceCreateJobProcedure); calls != 0 {
				t.Errorf("the server gets %d requests, want none", calls)
			}
		})
	}
	t.Run("just under the limit", func(t *testing.T) {
		plane := &startsPlane{}
		text := strings.Repeat("a", maxCall-1000)
		if got := runStart(t, plane.serve(t).URL, strings.NewReader(text), "--repo", "owner/repo", "--title", "A long one", "-"); got.code != 0 || plane.one(t).GetPrompt() != text {
			t.Errorf("exit code = %d, stderr = %.200q; want the whole text on the server", got.code, got.stderr)
		}
	})
	t.Run("without an end", func(t *testing.T) {
		stdin := &endlessInput{}
		plane := &startsPlane{}
		requireError(t, runStart(t, plane.serve(t).URL, stdin, "--repo", "owner/repo", "--json", "-"), 2, "usage")
		if stdin.read > 8*maxCall {
			t.Errorf("the command read %d bytes, want it to stop after the limit", stdin.read)
		}
	})
}

func TestCtrlCEndsAStartThatReadsStdin(t *testing.T) {
	plane := &startsPlane{}
	requireInterruptWhileItReads(t, jobArgs(plane.serve(t).URL, "start", "--repo", "owner/repo", "--json", "-")...)
	plane.requireNoJob(t)
}

func TestStartTakesTheRepositoryOfTheFolderAndSaysWhichOne(t *testing.T) {
	for name, test := range map[string]struct{ origin, flag, want string }{
		"a short form":    {"git@github.com:acme/shop.git", "", "acme/shop"},
		"a password":      {"https://ana:hunter2@github.com/acme/shop.git", "", "acme/shop"},
		"a port of ssh":   {"ssh://git@codeberg.org:2222/acme/shop.git", "", "codeberg.org/acme/shop"},
		"a port of a web": {"https://git.example.com:8443/acme/shop", "", "git.example.com:8443/acme/shop"},
		"a flag":          {"https://github.com/acme/shop", "https://github.com/owner/repo.git", "owner/repo"},
	} {
		t.Run(name, func(t *testing.T) {
			clone, want := newBlamedClone(t), test.want
			clone.git("remote", "set-url", "origin", test.origin)
			below := filepath.Join(clone.directory, "a", "b")
			if err := os.MkdirAll(below, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Chdir(below)
			plane := &startsPlane{connected: []string{want}}
			args := []string{"Fix it"}
			if test.flag != "" {
				args = append(args, "--repo", test.flag)
			}
			got := runStart(t, plane.serve(t).URL, unreadInput{t}, args...)
			if asked := plane.one(t); asked.Repository != want {
				t.Errorf("the job starts in %q, want %q", asked.Repository, want)
			}
			requireSays(t, requireAnswer(t, got), "in "+want)
			if strings.Contains(got.stdout+got.stderr, "hunter2") {
				t.Errorf("the command shows the password of origin: %+v", got)
			}
		})
	}
}

func TestStartGuessesNoRepository(t *testing.T) {
	inClone := func(change func(blamedClone)) func(t *testing.T) string {
		return func(t *testing.T) string {
			clone := newBlamedClone(t)
			change(clone)
			return clone.directory
		}
	}
	for name, test := range map[string]struct {
		folder func(t *testing.T) string
		args   []string
	}{
		"no clone":                   {func(t *testing.T) string { return t.TempDir() }, nil},
		"no origin":                  {inClone(func(c blamedClone) { c.git("remote", "rename", "origin", "upstream") }), nil},
		"an origin on this machine":  {inClone(func(c blamedClone) { c.git("remote", "set-url", "origin", "/srv/hunter2/repo.git") }), nil},
		"an empty flag":              {inClone(func(blamedClone) {}), []string{"--repo", ""}},
		"a flag that is no name":     {inClone(func(blamedClone) {}), []string{"--repo", "repo"}},
		"a flag that has a password": {inClone(func(blamedClone) {}), []string{"--repo", "https://ana:hunter2@github.com/owner/repo"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(test.folder(t))
			plane := &startsPlane{}
			url := plane.serve(t).URL
			for _, form := range textAndJSON {
				got := runStart(t, url, unreadInput{t}, slices.Concat([]string{"Fix it"}, test.args, form)...)
				if form == nil {
					requireTextError(t, got, 2)
				} else {
					requireError(t, got, 2, "usage")
				}
				requireSays(t, got.stderr, "--repo")
				if strings.Contains(got.stderr, "hunter2") {
					t.Errorf("the error shows a password: %s", got.stderr)
				}
			}
			plane.requireNoJob(t)
		})
	}
}

func TestStartNamesTheJobAndHowToFollowIt(t *testing.T) {
	_, configPath := otherFolder(t)
	plane := &startsPlane{}
	url := plane.serve(t).URL
	args := []string{"--repo", "owner/repo", "--config", configPath}

	text := requireAnswer(t, runStart(t, url, unreadInput{t}, append(args, "Fix the toast\nIt hides the button.")...))

	requireSays(t, text, "Started j_000000000000abc0", `"Fix the toast"`, "in owner/repo")
	if strings.Contains(text, "hides the button") {
		t.Errorf("want the title and not the whole prompt:\n%s", text)
	}
	requireNextCommands(t, text, configPath, "tsune job show j_000000000000abc0", "tsune job log j_000000000000abc0")

	got := requireAnswer(t, runStart(t, url, unreadInput{t}, append(args, "Another job", "--json")...))
	requireMessage(t, got, &tsunev1.CreateJobResponse{Job: plane.byKey()[plane.asked()[1].Key], Created: true})
}

func TestEachStartIsAJobOfItsOwnUnlessItHasAKey(t *testing.T) {
	plane := &startsPlane{}
	url := plane.serve(t).URL
	start := func(args ...string) string {
		return requireAnswer(t, runStart(t, url, unreadInput{t}, append([]string{"--repo", "owner/repo"}, args...)...))
	}
	first, second := start("Fix the toast"), start("Fix the toast")
	if first == second || len(plane.byKey()) != 2 {
		t.Fatalf("two starts give %q and %q, want two jobs", first, second)
	}
	for _, asked := range plane.asked() {
		if len(asked.Key) < 16 {
			t.Errorf("the key %q is easy to use twice, want a random one", asked.Key)
		}
	}

	withKey := []string{"--key", "nightly-2026-12-01"}
	third := start(append(withKey, "Fix the toast again")...)
	fourth := start(append(withKey, "Another text")...)
	requireSays(t, third, "Started j_000000000000abc2")
	requireSays(t, fourth, "j_000000000000abc2", `"Fix the toast again"`, "owner/repo", "already", "key")
	if strings.Contains(fourth, "Started j_") || strings.Contains(fourth, "Another text") || len(plane.byKey()) != 3 {
		t.Errorf("the second start with one key says %q, want it to say that it started nothing", fourth)
	}
	requireNextCommands(t, fourth, "", "tsune job show j_000000000000abc2")
	fifth := start(append(withKey, "Another text", "--json")...)
	requireMessage(t, fifth, &tsunev1.CreateJobResponse{Job: plane.byKey()["nightly-2026-12-01"]})

	requireError(t, runStart(t, url, unreadInput{t}, "--repo", "owner/repo", "Fix it", "--key", "", "--json"), 2, "usage")
	if len(plane.byKey()) != 3 {
		t.Error("an empty key starts a job, and the script believes that the key protects it")
	}
}

func TestAnIssueThatHasAJobStartsNoSecondOne(t *testing.T) {
	plane := &startsPlane{}
	url := plane.serve(t).URL
	args := []string{"--repo", "owner/repo", "--issue", "12"}
	requireSays(t, requireAnswer(t, runStart(t, url, unreadInput{t}, args...)), "Started j_000000000000abc0", "The title of issue 12")
	again := requireAnswer(t, runStart(t, url, unreadInput{t}, args...))
	requireSays(t, again, "already", "j_000000000000abc0", "The title of issue 12", "active job for issue 12")
	if strings.Contains(again, "Started j_") || regexp.MustCompile(`(?i)\bkey\b`).MatchString(again) {
		t.Errorf("the second start says %q, want the issue as the reason, because the person gave no key", again)
	}
}

func TestAnAnswerThatGotLostLeavesTheKeyToTryAgain(t *testing.T) {
	wait := operatorCallTimeout
	operatorCallTimeout = 300 * time.Millisecond
	t.Cleanup(func() { operatorCallTimeout = wait })
	afterwork := map[string]func(w http.ResponseWriter, r *http.Request) bool{
		"the connection breaks": func(http.ResponseWriter, *http.Request) bool { return false },
		"the server hangs":      func(_ http.ResponseWriter, r *http.Request) bool { <-r.Context().Done(); return false },
		"a proxy answers": func(w http.ResponseWriter, r *http.Request) bool {
			signInPage(http.StatusBadGateway)(w, r)
			return true
		},
		"the server fails after it started the job": func(w http.ResponseWriter, r *http.Request) bool {
			refuseWith(connect.CodeInternal, "internal error")(w, r)
			return true
		},
	}
	exits := map[string]int{"the server fails after it started the job": 1}
	for name, answer := range afterwork {
		for _, form := range textAndJSON {
			for _, given := range [][]string{nil, {"--key", "mine"}} {
				t.Run(strings.TrimSpace(name+" "+strings.Join(slices.Concat(form, given), " ")), func(t *testing.T) {
					plane := &startsPlane{afterwork: answer}
					url := plane.serve(t).URL
					args := slices.Concat([]string{"--repo", "owner/repo", "Fix the toast"}, form)
					got := runStart(t, url, unreadInput{t}, slices.Concat(args, given)...)

					said, exit := got.stderr, cmp.Or(exits[name], 5)
					if form == nil {
						requireTextError(t, got, exit)
					} else {
						said = requireError(t, got, exit, map[int]string{1: "failed", 5: "unreachable"}[exit])
					}
					requireSays(t, said, "may exist")
					if strings.Contains(said, "Fix the toast") {
						t.Errorf("the error repeats the text of the job: %q", said)
					}
					key := namedKey.FindStringSubmatch(said)
					if key == nil || key[1] != plane.one(t).Key {
						t.Fatalf("the error is %q, want it to name --key %s", said, plane.one(t).Key)
					}

					plane.afterwork = nil
					again := runStart(t, url, unreadInput{t}, "--repo", "owner/repo", "Fix the toast", "--key", key[1])
					requireSays(t, requireAnswer(t, again), "already", "j_000000000000abc0")
					if len(plane.byKey()) != 1 {
						t.Errorf("the server has %d jobs, want the one of the first try", len(plane.byKey()))
					}
				})
			}
		}
	}
}

func TestCtrlCDuringTheCallLeavesTheKeyToo(t *testing.T) {
	ctx, interrupt := context.WithCancel(t.Context())
	defer interrupt()
	plane := &startsPlane{afterwork: func(_ http.ResponseWriter, r *http.Request) bool {
		interrupt()
		<-r.Context().Done()
		return false
	}}
	args := jobArgs(plane.serve(t).URL, "start", "--repo", "owner/repo", "Fix the toast", "--json")
	var stdout, stderr bytes.Buffer
	code := Execute(ctx, args, unreadInput{t}, &stdout, &stderr, "test")
	said := requireError(t, commandRun{code, stdout.String(), stderr.String()}, 130, "interrupted")
	if key := namedKey.FindStringSubmatch(said); key == nil || key[1] != plane.one(t).Key {
		t.Errorf("the message is %q, want it to name --key %s, because the job may exist", said, plane.one(t).Key)
	}
}

func TestAKeyInAnErrorCannotControlTheTerminal(t *testing.T) {
	ctx, interrupt := context.WithCancel(t.Context())
	defer interrupt()
	for name, answer := range map[string]func(w http.ResponseWriter, r *http.Request) bool{
		"the connection breaks": func(http.ResponseWriter, *http.Request) bool { return false },
		"Ctrl+C":                func(_ http.ResponseWriter, r *http.Request) bool { interrupt(); <-r.Context().Done(); return false },
	} {
		during := t.Context()
		if name == "Ctrl+C" {
			during = ctx
		}
		plane := &startsPlane{afterwork: answer}
		args := jobArgs(plane.serve(t).URL, "start", "--repo", "owner/repo", "Fix the toast", "--key", "mine\x1b[2J\u202e")
		var stdout, stderr bytes.Buffer
		code := Execute(during, args, unreadInput{t}, &stdout, &stderr, "test")
		requireTextError(t, commandRun{code, stdout.String(), stderr.String()}, map[bool]int{true: 130, false: 5}[name == "Ctrl+C"])
		requireSays(t, stderr.String(), "may exist", "--key", "mine")
	}
}

func TestACallThatRepeatsItselfDidStartTheJob(t *testing.T) {
	answer := &tsunev1.CreateJobResponse{Job: &tsunev1.Job{Id: "j_5be2d863b6ca1daf", Title: "Fix the toast", Repository: "owner/repo"}}
	url := serveAnswers(t, apiAnswers{tsunev1connect.JobServiceCreateJobProcedure: answer}, refuseWith(connect.CodeUnimplemented, "no such method")).URL
	said := requireAnswer(t, runStart(t, url, unreadInput{t}, "--repo", "owner/repo", "Fix the toast"))
	requireSays(t, said, "Started j_5be2d863b6ca1daf")
	if strings.Contains(said, "already") {
		t.Errorf("the command says %q, and nobody else can have its random key", said)
	}
}

func TestAFlagThatTheServerCannotTakeIsWrongUse(t *testing.T) {
	plane := &startsPlane{}
	url := plane.serve(t).URL
	for _, flag := range []string{"--pipeline", "--base", "--title"} {
		for _, empty := range []string{"", " "} {
			requireSays(t, requireError(t, runStart(t, url, unreadInput{t}, "--repo", "owner/repo", "Fix it", flag, empty, "--json"), 2, "usage"), flag)
		}
	}
	for flag, value := range map[string]string{"--pipeline": "a\xff", "--base": "a\xff", "--title": "a\xff", "--key": "a\xff", "--runs-on": "a\xff", "--input": "a=\xff"} {
		requireSays(t, requireError(t, runStart(t, url, unreadInput{t}, "--repo", "owner/repo", "Fix it", flag, value, "--json"), 2, "usage"), "UTF-8")
	}
	if len(plane.asked()) != 0 {
		t.Errorf("the server got %v, want nothing", plane.asked())
	}
}

func TestAStartThatWasRefusedNamesNoKey(t *testing.T) {
	gone := recordCalls(t, http.NotFoundHandler())
	gone.Close()
	refused := func(code connect.Code) *startsPlane {
		return &startsPlane{refusal: connect.NewError(code, errors.New("dev may not write to owner/repo"))}
	}
	urls := map[string]string{
		"no server":     gone.URL,
		"no permission": refused(connect.CodePermissionDenied).serve(t).URL,
		"not found":     refused(connect.CodeNotFound).serve(t).URL,
		"wrong value":   refused(connect.CodeInvalidArgument).serve(t).URL,
	}
	for _, name := range slices.Sorted(maps.Keys(urls)) {
		got := runStart(t, urls[name], unreadInput{t}, "--repo", "owner/repo", "Fix the toast")
		if exit := map[string]int{"no server": 5, "no permission": 6, "not found": 3, "wrong value": 2}[name]; got.code != exit {
			t.Errorf("%s: got %+v, want exit code %d", name, got, exit)
		}
		if strings.Contains(got.stderr, "--key") || strings.Contains(got.stderr, "may exist") {
			t.Errorf("%s: the command says %q, and no job can exist", name, got.stderr)
		}
	}
}

func TestARepositoryThatIsNotConnectedNamesTheCommandThatConnectsIt(t *testing.T) {
	_, configPath := otherFolder(t)
	plane := &startsPlane{}
	url := plane.serve(t).URL
	for _, work := range [][]string{{"Fix it"}, {"--issue", "12"}} {
		for _, form := range textAndJSON {
			got := runStart(t, url, unreadInput{t}, slices.Concat([]string{"--repo", "acme/shop", "--config", configPath}, work, form)...)
			said := got.stderr
			if form == nil {
				requireTextError(t, got, 2)
			} else {
				said = requireError(t, got, 2, "usage")
			}
			requireSays(t, said, "acme/shop", "not connected", "or you cannot read it", "invalid request: repository")
			requireNextCommands(t, said, configPath, "tsune project add acme/shop")
		}
	}
	other := runStart(t, url, unreadInput{t}, "--repo", "owner/repo", "--pipeline", "gone", "Fix it")
	requireTextError(t, other, 2)
	requireSays(t, other.stderr, `pipeline "gone" does not exist`)
	if strings.Contains(other.stderr, "project add") {
		t.Errorf("the command says %q, and the repository is connected", other.stderr)
	}
}

func TestALineOfTheServerAboutTheRepositoryIsNotOneOfTheCommand(t *testing.T) {
	plane := &startsPlane{refusal: connect.NewError(connect.CodeInvalidArgument, errors.New("no such repository\ntsune: a line of the server"))}
	got := runStart(t, plane.serve(t).URL, unreadInput{t}, "--repo", "acme/shop", "Fix it")
	requireTextError(t, got, 2)
	requireSays(t, got.stderr, "not connected", "\n  tsune: a line of the server")
}

func TestAnInputNeedsANameAndNamesItOnce(t *testing.T) {
	plane := &startsPlane{}
	url := plane.serve(t).URL
	for name, inputs := range map[string][]string{
		"no value": {"--input", "level"}, "no name": {"--input", "=high"}, "a name twice": {"--input", "level=low", "--input", "level=high"},
	} {
		requireSays(t, requireError(t, runStart(t, url, unreadInput{t}, slices.Concat([]string{"--repo", "owner/repo", "Fix it", "--json"}, inputs)...), 2, "usage"), "--input")
		if len(plane.byKey()) != 0 {
			t.Errorf("%s starts a job", name)
		}
	}
}

func TestTheHelpOfStartSaysThatTsuneKeepsTheText(t *testing.T) {
	help := requireAnswer(t, runCommand(t, "job", "start", "--help"))
	requireSays(t, help, "Tsune stores the prompt", "Do not put a secret in it", "credentials", "stdin", "--file")
	requireSays(t, help, "a key counts apart for a prompt and for an issue")
}

func TestStartOnARealControlPlane(t *testing.T) {
	plane, github := realPlane(t)
	github.SetPermission(planetest.Repository, "2", forge.PermissionRead)
	member := plane.TokenOf(t, plane.NewTeam(t).Member, identity.ScopeRun)
	start := func(client *planetest.Client, stdin string, args ...string) commandRun {
		return runStart(t, plane.URL, strings.NewReader(stdin), slices.Concat([]string{"--repo", planetest.Repository, "--token", client.Token}, args)...)
	}
	long := "Fix the toast\n" + strings.Repeat("a", maxCall-1000)
	first := requireAnswer(t, start(plane.Operator, long, "-", "--key", "nightly"))
	requireSays(t, first, "Started j_", `"Fix the toast"`, "in "+planetest.Repository)
	requireSays(t, requireAnswer(t, start(plane.Operator, "Another text", "-", "--key", "nightly")), "already", `"Fix the toast"`)
	requireSays(t, requireError(t, start(member, "", "Fix it", "--json"), 6, "not_allowed"), "write")
	if list := listedIn(t, requireAnswer(t, runAs(t, plane, plane.Operator, "list", "--json"))); list.Total != 1 {
		t.Errorf("the server has %d jobs, want 1", list.Total)
	}
}
