package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
)

var waitingCommands = map[string][]string{
	"eval report":  {"eval", "report", "--wait", "9c1e"},
	"eval compare": {"eval", "compare", "--wait", "9c1e", "8b2d"},
}

// A call over a socket would stop the fake clock of synctest.
type inMemory struct{ http.Handler }

func (m inMemory) RoundTrip(request *http.Request) (response *http.Response, err error) {
	defer func() {
		if problem := recover(); problem == http.ErrAbortHandler {
			err = errors.New("connection refused")
		} else if problem != nil {
			panic(problem)
		}
	}()
	recorder := httptest.NewRecorder()
	m.ServeHTTP(recorder, request)
	if err := request.Context().Err(); err != nil {
		return nil, err
	}
	return recorder.Result(), nil
}

func nothingListens(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }

func neverAnswers(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }

func signInPage(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(status)
		_, _ = w.Write([]byte("<html><title>Sign in</title></html>"))
	}
}

func isGetServer(r *http.Request) bool {
	return r.URL.Path == "/api"+tsunev1connect.ServerServiceGetServerProcedure
}

func waitOnFakeClock(t *testing.T, limit time.Duration, args []string, answer http.HandlerFunc) commandRun {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	return runOnFakeClock(ctx, args, answer)
}

func runOnFakeClock(ctx context.Context, args []string, answer http.HandlerFunc) commandRun {
	before := commandTransport
	commandTransport = func() http.RoundTripper { return inMemory{answer} }
	defer func() { commandTransport = before }()
	var stdout, stderr bytes.Buffer
	code := Execute(ctx, slices.Concat(args, []string{"--url", "http://tsune.example.test", "--token", secretToken}), strings.NewReader(""), &stdout, &stderr, "test")
	return commandRun{code, stdout.String(), stderr.String()}
}

func answerLook(t *testing.T, w http.ResponseWriter, r *http.Request, state tsunev1.JobState) {
	switch r.URL.Path {
	case "/api" + tsunev1connect.ServerServiceGetServerProcedure:
		writeMessage(t, w, &tsunev1.GetServerResponse{ApiRevision: clientRevision.Revision, OldestClientRevision: clientRevision.OldestAccepted})
	case "/api" + tsunev1connect.EvalServiceGetEvalProcedure:
		writeMessage(t, w, evalWith(state))
	case "/api" + tsunev1connect.EvalServiceCompareEvalsProcedure:
		writeMessage(t, w, &tsunev1.CompareEvalsResponse{JobIds: []string{"j_1"}})
	default:
		t.Errorf("the command called %s", r.URL.Path)
	}
}

func TestAWaitEndsAfterTenMinutesWithNoAnswer(t *testing.T) {
	for name, fault := range map[string]struct {
		answer    http.HandlerFunc
		getServer bool
		code      string
	}{
		"nothing listens":                      {nothingListens, true, "unreachable"},
		"it hangs":                             {neverAnswers, true, "unreachable"},
		"a sign-in page with the status 200":   {signInPage(http.StatusOK), true, "unreachable"},
		"a proxy has no server":                {signInPage(http.StatusBadGateway), true, "unreachable"},
		"only the call for the eval hangs":     {neverAnswers, false, "unreachable"},
		"the control plane cannot do the work": {nil, false, "unavailable"},
		"the control plane has too many calls": {refuseWith(connect.CodeResourceExhausted, "too many calls"), false, "unavailable"},
	} {
		for path, args := range waitingCommands {
			for _, form := range textAndJSON {
				t.Run(fmt.Sprint(name, "/", path, form), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						start, faults := time.Now(), 0
						var answered time.Time
						got := waitOnFakeClock(t, 6*time.Hour, slices.Concat(args, form), func(w http.ResponseWriter, r *http.Request) {
							switch {
							case time.Since(start) < 25*time.Minute:
								answerLook(t, w, r, tsunev1.JobState_JOB_STATE_RUNNING)
								answered = time.Now()
							case isGetServer(r) && !fault.getServer:
								answerLook(t, w, r, tsunev1.JobState_JOB_STATE_RUNNING)
							case fault.answer == nil:
								faults++
								refuseWith(connect.CodeUnavailable, fmt.Sprintf("restart %d.", faults))(w, r)
							default:
								fault.answer(w, r)
							}
						})
						if silent := time.Since(answered); silent < 9*time.Minute || silent > 11*time.Minute {
							t.Errorf("the command ended %s after the last answer, want about 10 minutes", silent)
						}
						last := got.stderr[strings.LastIndex(strings.TrimSuffix(got.stderr, "\n"), "\n")+1:]
						if form == nil {
							requireTextError(t, got, 5)
						} else {
							last = requireError(t, got, 5, fault.code)
						}
						if fault.answer == nil && !strings.Contains(last, fmt.Sprintf("restart %d.", faults)) {
							t.Errorf("the error is %q, want the last one, which is restart %d", last, faults)
						}
						if strings.Contains(last, "asking again") {
							t.Errorf("the last line is %q, want an error and not a note", last)
						}
					})
				})
			}
		}
	}
}

func TestAWaitOfHoursGoesOnAfterEachAnswer(t *testing.T) {
	for path, args := range waitingCommands {
		t.Run(path, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start, faults := time.Now(), 0
				got := waitOnFakeClock(t, 6*time.Hour, append(slices.Clone(args), "--json"), func(w http.ResponseWriter, r *http.Request) {
					waited := time.Since(start)
					switch {
					case waited > 3*time.Hour:
						answerLook(t, w, r, tsunev1.JobState_JOB_STATE_PR_READY)
					case isGetServer(r) || int(waited.Minutes())%9 == 0:
						answerLook(t, w, r, tsunev1.JobState_JOB_STATE_RUNNING)
					default:
						faults++
						refuseWith(connect.CodeUnavailable, "restarting")(w, r)
					}
				})
				if waited := time.Since(start); got.code != 0 || waited < 3*time.Hour || faults < 100 {
					t.Errorf("exit code = %d after %s and %d faults, want 0 after 3 hours", got.code, waited, faults)
				}
			})
		})
	}
}

func TestAWaitEndsAtOnceWhenTheCallerMayNotRead(t *testing.T) {
	for name, fault := range map[string]http.HandlerFunc{
		"a sign-in page with the status 401":  signInPage(http.StatusUnauthorized),
		"a sign-in page with the status 403":  signInPage(http.StatusForbidden),
		"the control plane refuses the token": refuseWith(connect.CodeUnauthenticated, "the token expired"),
		"the control plane refuses the call":  refuseWith(connect.CodePermissionDenied, "the owner may not read"),
	} {
		for _, onlyEval := range []bool{false, true} {
			for path, args := range waitingCommands {
				t.Run(fmt.Sprint(name, "/", path, onlyEval), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						start := time.Now()
						got := waitOnFakeClock(t, time.Hour, append(slices.Clone(args), "--json"), func(w http.ResponseWriter, r *http.Request) {
							if time.Since(start) < time.Minute || onlyEval && isGetServer(r) {
								answerLook(t, w, r, tsunev1.JobState_JOB_STATE_RUNNING)
								return
							}
							fault(w, r)
						})
						requireError(t, got, 6, "not_allowed")
						if waited := time.Since(start); waited != time.Minute || strings.Contains(got.stderr, "asking again") {
							t.Errorf("the command ended after %s, want the end at the first refusal, after 1 minute; stderr = %.300q", waited, got.stderr)
						}
					})
				})
			}
		}
	}
}

func TestAnInterruptDuringALookSaysNothingAboutAnotherLook(t *testing.T) {
	for path, args := range waitingCommands {
		t.Run(path, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				ctx, interrupt := context.WithCancel(t.Context())
				time.AfterFunc(evalPollInterval+time.Second, interrupt)
				got := runOnFakeClock(ctx, args, func(w http.ResponseWriter, r *http.Request) {
					if time.Since(start) > 0 {
						neverAnswers(w, r)
						return
					}
					answerLook(t, w, r, tsunev1.JobState_JOB_STATE_RUNNING)
				})
				if got != (commandRun{130, "", "tsune: interrupted\n"}) {
					t.Errorf("got %+v, want 130 and only the interrupt", got)
				}
			})
		})
	}
}

func TestAnErrorAfterTheStartWithNoKindIsNoWrongUse(t *testing.T) {
	for path, args := range waitingCommands {
		for _, form := range textAndJSON {
			t.Run(fmt.Sprint(path, form), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					// A deadline of the caller is the one error that no part of a command gives a kind.
					got := waitOnFakeClock(t, time.Hour+evalPollInterval/2, slices.Concat(args, form), func(w http.ResponseWriter, r *http.Request) {
						answerLook(t, w, r, tsunev1.JobState_JOB_STATE_RUNNING)
					})
					if form == nil {
						requireTextError(t, got, 1)
					} else {
						requireError(t, got, 1, "failed")
					}
				})
			})
		}
	}
}
