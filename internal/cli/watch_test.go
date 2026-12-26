package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/jobclient"
	"github.com/LeonBerner/tsune/internal/jobclient/jobclienttest"
)

var watchedServer = serverFlags{url: "http://tsune.example.test", token: secretToken}

type watchJobsAnswer func(ctx context.Context, stream *connect.ServerStream[tsunev1.WatchJobsResponse]) error

type watchedPlane struct {
	tsunev1connect.UnimplementedJobServiceHandler
	answer watchJobsAnswer
}

func (p watchedPlane) WatchJobs(ctx context.Context, _ *connect.Request[tsunev1.WatchJobsRequest], stream *connect.ServerStream[tsunev1.WatchJobsResponse]) error {
	return p.answer(ctx, stream)
}

func (a watchJobsAnswer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, handler := tsunev1connect.NewJobServiceHandler(watchedPlane{answer: a})
	http.StripPrefix("/api", handler).ServeHTTP(w, r)
}

func refusesWatch(code connect.Code, message string) http.Handler {
	return watchJobsAnswer(func(context.Context, *connect.ServerStream[tsunev1.WatchJobsResponse]) error {
		return connect.NewError(code, errors.New(message))
	})
}

func keepsWatching(ctx context.Context, stream *connect.ServerStream[tsunev1.WatchJobsResponse]) error {
	_ = stream.Send(&tsunev1.WatchJobsResponse{})
	<-ctx.Done()
	return ctx.Err()
}

func serveInMemory(t *testing.T, server getServer, watch http.Handler) {
	t.Helper()
	mux := onlyServerService(server)
	mux.Handle("/api"+tsunev1connect.JobServiceWatchJobsProcedure, watch)
	useInMemory(t, mux)
}

func useInMemory(t *testing.T, handler http.Handler) {
	t.Helper()
	useTransport(t, jobclienttest.Serve(t, handler))
}

func useTransport(t *testing.T, transport http.RoundTripper) {
	t.Helper()
	before := commandTransport
	commandTransport = func() http.RoundTripper { return transport }
	t.Cleanup(func() { commandTransport = before })
}

func watching(t *testing.T, limit time.Duration, server serverFlags, configPath string) *jobclient.Watch[jobclient.JobsUpdate] {
	t.Helper()
	return watchJobs(patientContext(t, limit), &commandOptions{configPath: configPath}, server, anyRevision)
}

func patientContext(t *testing.T, limit time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	t.Cleanup(cancel)
	return ctx
}

func nextUpdate[Update any](t *testing.T, watch *jobclient.Watch[Update], enough func(Update) bool) Update {
	t.Helper()
	for {
		update, err := watch.Next()
		if err != nil {
			t.Fatalf("the watch ended: %v", err)
		}
		if enough(update) {
			return update
		}
	}
}

func readsAgain(update jobclient.JobsUpdate) bool { return update.ReadAgain }

func isLost(update jobclient.JobsUpdate) bool { return update.Connection.State == jobclient.Lost }

func endOf[Update any](watch *jobclient.Watch[Update]) (err error) {
	for err == nil {
		_, err = watch.Next()
	}
	return err
}

func requireKind(t *testing.T, err error, kind failureKind, says string) {
	t.Helper()
	known, ok := errors.AsType[*failure](err)
	if !ok || known.kind != kind || !strings.Contains(err.Error(), says) || strings.Contains(err.Error(), secretToken) {
		t.Errorf("the error is %v, want %q of the kind %v", err, says, kind)
	}
}

func TestAWatchSendsTheTokenAndReadsARealControlPlane(t *testing.T) {
	plane, _ := realPlane(t)
	server := serverFlags{url: plane.URL, token: plane.Operator.Token}

	all := watching(t, 20*time.Second, server, "")
	nextUpdate(t, all, readsAgain)
	job := startIn(t, plane, planetest.Repository)
	nextUpdate(t, all, func(update jobclient.JobsUpdate) bool { return slices.Contains(update.Changed, job.Id) })

	one := watchJob(patientContext(t, 20*time.Second), &commandOptions{}, server, anyRevision, job.Id, new(int64(0)))
	nextUpdate(t, one, func(update jobclient.JobUpdate) bool {
		return len(update.Events) > 0 && update.Events[0].Seq == 1 && update.Events[0].Type == "job.created"
	})
}

func TestAWatchWithATokenThatARealControlPlaneRefusesEnds(t *testing.T) {
	plane, _ := realPlane(t)
	requireKind(t, endOf(watching(t, 20*time.Second, serverFlags{url: plane.URL, token: secretToken}, "")), notAllowed, "")
}

func TestAWatchOutlivesTheTimeLimitOfACall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		connections := 0
		serveInMemory(t, atRevision(clientRevision), watchJobsAnswer(func(ctx context.Context, stream *connect.ServerStream[tsunev1.WatchJobsResponse]) error {
			connections++
			_ = stream.Send(&tsunev1.WatchJobsResponse{})
			for range 10 * operatorCallTimeout / (30 * time.Second) {
				time.Sleep(30 * time.Second)
				_ = stream.Send(&tsunev1.WatchJobsResponse{Heartbeat: true})
			}
			_ = stream.Send(&tsunev1.WatchJobsResponse{JobId: jobID})
			<-ctx.Done()
			return ctx.Err()
		}))
		nextUpdate(t, watching(t, time.Hour, watchedServer, ""), func(update jobclient.JobsUpdate) bool { return slices.Contains(update.Changed, jobID) })
		synctest.Wait()
		if connections != 1 {
			t.Errorf("the watch opened %d connections, want one", connections)
		}
	})
}

func TestAWatchEndsWithTheErrorOfACommandWhenNoTryCanRepairIt(t *testing.T) {
	for name, test := range map[string]struct {
		answer http.Handler
		kind   failureKind
		says   string
	}{
		"the token is refused":            {refusesWatch(connect.CodeUnauthenticated, "the token is not valid"), notAllowed, "the token is not valid"},
		"the token cannot read":           {refusesWatch(connect.CodePermissionDenied, "the token cannot read"), notAllowed, "the token cannot read"},
		"the job is gone":                 {refusesWatch(connect.CodeNotFound, "no such job"), notFound, "no such job"},
		"the seq is after the log":        {refusesWatch(connect.CodeInvalidArgument, "since_seq 9 is not in the log"), usage, "since_seq 9"},
		"the server does not know a call": {refusesWatch(connect.CodeUnimplemented, "not here"), oldRevision, "not here"},
		"an old server has no such page":  {http.NotFoundHandler(), oldRevision, "update the server"},
		"a proxy needs a sign-in":         {signInPage(http.StatusUnauthorized), notAllowed, "proxy"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tries := 0
				serveInMemory(t, atRevision(clientRevision), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					tries++
					test.answer.ServeHTTP(w, r)
				}))
				requireKind(t, endOf(watching(t, time.Hour, watchedServer, "")), test.kind, test.says)
				synctest.Wait()
				if tries != 1 {
					t.Errorf("the watch tried %d times, want one", tries)
				}
			})
		})
	}
}

func TestAWatchOfAnAddressThatIsNoURLEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		requireKind(t, endOf(watching(t, time.Hour, serverFlags{url: "tsune.example.test", token: secretToken}, "")), usage, "invalid control plane URL")
	})
}

func TestAWatchTriesAgainAfterAFaultThatCanPassAndSaysWhatItWas(t *testing.T) {
	for name, test := range map[string]struct {
		answer    http.Handler
		eachCall  bool
		kind      failureKind
		whyItSays string
	}{
		"nothing listens":           {http.HandlerFunc(nothingListens), true, unreachable, "could not reach control plane"},
		"a proxy has no server":     {signInPage(http.StatusBadGateway), true, unreachable, "could not reach control plane"},
		"only the stream breaks":    {http.HandlerFunc(nothingListens), false, unreachable, "could not reach control plane"},
		"the server stops":          {refusesWatch(connect.CodeUnavailable, "tsune is shutting down"), false, unavailable, "tsune is shutting down"},
		"the server has a fault":    {refusesWatch(connect.CodeInternal, "internal error"), false, failed, "internal error"},
		"the server has many calls": {refusesWatch(connect.CodeResourceExhausted, "too many calls"), false, unavailable, "too many calls"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				works := onlyServerService(atRevision(clientRevision))
				works.Handle("/api"+tsunev1connect.JobServiceWatchJobsProcedure, watchJobsAnswer(keepsWatching))
				tries := 0
				useInMemory(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if test.eachCall || !isGetServer(r) {
						if tries++; tries <= 3 {
							test.answer.ServeHTTP(w, r)
							return
						}
					}
					works.ServeHTTP(w, r)
				}))
				watch := watching(t, time.Hour, watchedServer, "")
				requireKind(t, nextUpdate(t, watch, isLost).Connection.Why, test.kind, test.whyItSays)
				nextUpdate(t, watch, readsAgain)
			})
		})
	}
}

func TestAWatchComesBackAfterTheNetworkDropsAConnectionWithoutAnEnd(t *testing.T) {
	for name, version := range map[string]int{"HTTP/1.1": 1, "HTTP/2": 2} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				works := onlyServerService(atRevision(clientRevision))
				works.Handle("/api"+tsunev1connect.JobServiceWatchJobsProcedure, watchJobsAnswer(keepsWatching))
				network := jobclienttest.ServeTLS(t, version == 2, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.ProtoMajor != version {
						t.Errorf("the call uses %s, want %s", r.Proto, name)
					}
					works.ServeHTTP(w, r)
				}))
				useTransport(t, network.Reach(commandTransport().(*http.Transport)))
				watch := watching(t, time.Hour, serverFlags{url: "https://example.com", token: secretToken}, "")
				nextUpdate(t, watch, readsAgain)

				network.Drop()
				dropped := time.Now()

				nextUpdate(t, watch, isLost)
				nextUpdate(t, watch, readsAgain)
				if after := time.Since(dropped); after > 2*time.Minute {
					t.Errorf("the watch works again after %s, want 2 minutes at most", after)
				}
			})
		})
	}
}

func TestAPageInPlaceOfTheServerEndsAWatchOnlyBeforeAConnectionWorked(t *testing.T) {
	for name, page := range map[string]struct {
		answer http.Handler
		kind   failureKind
		says   string
	}{
		"401":         {signInPage(http.StatusUnauthorized), notAllowed, "proxy"},
		"403":         {signInPage(http.StatusForbidden), notAllowed, "proxy"},
		"404":         {http.NotFoundHandler(), oldRevision, "not that of a control plane"},
		"401 in JSON": {gatewayAnswer(http.StatusUnauthorized, "Unauthorized"), notAllowed, "Unauthorized"},
		"404 in JSON": {gatewayAnswer(http.StatusNotFound, "Not Found"), oldRevision, "not that of a control plane"},
	} {
		for when, worked := range map[string]bool{"at the first connection": false, "after a connection that worked": true} {
			t.Run(name+" "+when, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					streams, pages := 0, 0
					works := onlyServerService(atRevision(clientRevision))
					works.Handle("/api"+tsunev1connect.JobServiceWatchJobsProcedure, watchJobsAnswer(func(ctx context.Context, stream *connect.ServerStream[tsunev1.WatchJobsResponse]) error {
						if streams++; streams > 1 {
							return keepsWatching(ctx, stream)
						}
						return stream.Send(&tsunev1.WatchJobsResponse{})
					}))
					useInMemory(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if pages < 3 && (streams > 0 || !worked) {
							pages++
							page.answer.ServeHTTP(w, r)
							return
						}
						works.ServeHTTP(w, r)
					}))
					watch := watching(t, time.Hour, watchedServer, "")
					if !worked {
						requireKind(t, endOf(watch), page.kind, page.says)
						if pages != 1 {
							t.Errorf("the watch asked %d times, want one", pages)
						}
						return
					}
					nextUpdate(t, watch, readsAgain)
					lost := nextUpdate(t, watch, func(update jobclient.JobsUpdate) bool {
						return isLost(update) && strings.Contains(update.Connection.Why.Error(), page.says)
					})
					requireKind(t, lost.Connection.Why, page.kind, page.says)
					nextUpdate(t, watch, readsAgain)
					if pages != 3 {
						t.Errorf("the watch asked %d times while the page was there, want 3", pages)
					}
				})
			})
		}
	}
}

func gatewayAnswer(status int, message string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
	}
}

func TestA401OnTheStreamEndsAWatchAlsoAfterAConnectionThatWorked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		streams := 0
		serveInMemory(t, atRevision(clientRevision), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if streams++; streams > 1 {
				signInPage(http.StatusUnauthorized)(w, r)
				return
			}
			watchJobsAnswer(func(_ context.Context, stream *connect.ServerStream[tsunev1.WatchJobsResponse]) error {
				return stream.Send(&tsunev1.WatchJobsResponse{})
			}).ServeHTTP(w, r)
		}))
		watch := watching(t, time.Hour, watchedServer, "")
		nextUpdate(t, watch, readsAgain)
		requireKind(t, endOf(watch), notAllowed, "401")
	})
}

func TestTheNormalEndOfAStreamIsNoFailure(t *testing.T) {
	for _, end := range []error{io.EOF, fmt.Errorf("the stream ended: %w", io.EOF)} {
		if got := (planeStream{}).failed(end); got != end {
			t.Errorf("the end %q becomes %#v, want it unchanged", end, got)
		}
	}
}

func TestANewConnectionFindsTheServerOfThisMachineAgain(t *testing.T) {
	for name, test := range map[string]struct {
		url             string
		second          string
		settingsAreAway bool
	}{
		"the server starts again":               {"", "127.0.0.1:41002", false},
		"the settings are away meanwhile":       {"", "127.0.0.1:41002", true},
		"the person gave the address, no token": {"http://127.0.0.1:41001", "127.0.0.1:41001", false},
	} {
		t.Run(name, func(t *testing.T) {
			clearServerVariables(t)
			const first = "127.0.0.1:41001"
			configPath := writeStateFiles(t, "", "mch_first")
			writeState(t, stateFileOf(configPath), "http://"+first)
			synctest.Test(t, func(t *testing.T) {
				unlock := lockFile(t, stateFileOf(configPath), syscall.LOCK_EX)
				move := func(from, to string) {
					if err := os.Rename(from, to); err != nil {
						t.Error(err)
					}
				}
				var calls []string
				serve := watchJobsAnswer(keepsWatching)
				mux := onlyServerService(atRevision(clientRevision))
				mux.HandleFunc("/api"+tsunev1connect.JobServiceWatchJobsProcedure, func(w http.ResponseWriter, r *http.Request) {
					calls = append(calls, r.Host+" "+r.Header.Get("Authorization"))
					if len(calls) > 1 {
						serve.ServeHTTP(w, r)
						return
					}
					unlock()
					if test.settingsAreAway {
						move(configPath, configPath+".away")
					}
					nothingListens(w, r)
				})
				useInMemory(t, mux)

				watch := watching(t, time.Hour, serverFlags{url: test.url}, configPath)
				nextUpdate(t, watch, func(update jobclient.JobsUpdate) bool {
					return isLost(update) && strings.Contains(update.Connection.Why.Error(), "no control plane runs")
				})
				if test.settingsAreAway {
					move(configPath+".away", configPath)
				}
				writeState(t, stateFileOf(configPath), "http://"+test.second)
				if err := os.WriteFile(strings.Replace(stateFileOf(configPath), controlPlaneStateFile, commandsTokenFile, 1), []byte("mch_second\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				lockFile(t, stateFileOf(configPath), syscall.LOCK_EX)
				nextUpdate(t, watch, readsAgain)
				synctest.Wait()
				if want := []string{first + " Bearer mch_first", test.second + " Bearer mch_second"}; !slices.Equal(calls, want) {
					t.Errorf("the streams went to %q, want %q", calls, want)
				}
			})
		})
	}
}

func TestANewConnectionChecksTheRevisionAgain(t *testing.T) {
	newer := revision.Side{Revision: clientRevision.Revision + 5, OldestAccepted: clientRevision.Revision + 1}
	older := revision.Side{Revision: clientRevision.Revision - 1, OldestAccepted: 1}
	for name, test := range map[string]struct {
		after revision.Side
		says  string
	}{
		"the server is too new for this client":       {newer, "update the client"},
		"the server went back to an earlier revision": {older, "update the server"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server, streams := clientRevision, 0
				serveInMemory(t, func() (*tsunev1.GetServerResponse, error) { return atRevision(server)() }, watchJobsAnswer(func(_ context.Context, stream *connect.ServerStream[tsunev1.WatchJobsResponse]) error {
					streams++
					_ = stream.Send(&tsunev1.WatchJobsResponse{})
					server = test.after
					return connect.NewError(connect.CodeUnavailable, errors.New("tsune is shutting down"))
				}))
				watch := watchJobs(patientContext(t, time.Hour), &commandOptions{}, watchedServer, clientRevision.Revision)
				requireKind(t, endOf(watch), oldRevision, test.says)
				synctest.Wait()
				if streams != 1 {
					t.Errorf("the watch opened %d streams, want none on a server that does not fit", streams)
				}
			})
		})
	}
}

func TestACancelOfAWatchIsNoFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		opened := make(chan struct{})
		serveInMemory(t, atRevision(clientRevision), watchJobsAnswer(func(ctx context.Context, _ *connect.ServerStream[tsunev1.WatchJobsResponse]) error {
			close(opened)
			<-ctx.Done()
			return ctx.Err()
		}))
		watch := watchJobs(ctx, &commandOptions{}, watchedServer, anyRevision)
		select {
		case <-opened:
		case <-time.After(time.Minute):
			t.Fatal("the watch opened no connection")
		}
		cancel()
		if err := endOf(watch); !errors.Is(err, context.Canceled) {
			t.Errorf("the watch ends with %v, want the cancel", err)
		} else if _, isFailure := errors.AsType[*failure](err); isFailure {
			t.Errorf("the watch ends with the failure %v, want only the cancel", err)
		}
	})
}
