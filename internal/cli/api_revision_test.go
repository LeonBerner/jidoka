package cli

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/database"
)

const getServerPath = "/api/tsune.v1.ServerService/GetServer"

type getServer func() (*tsunev1.GetServerResponse, error)

func (g getServer) GetServer(context.Context, *connect.Request[tsunev1.GetServerRequest]) (*connect.Response[tsunev1.GetServerResponse], error) {
	answer, err := g()
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(answer), nil
}

func atRevision(server revision.Side) getServer {
	return func() (*tsunev1.GetServerResponse, error) {
		return &tsunev1.GetServerResponse{ApiRevision: server.Revision, OldestClientRevision: server.OldestAccepted}, nil
	}
}

func onlyServerService(server getServer) *http.ServeMux {
	mux := http.NewServeMux()
	path, handler := tsunev1connect.NewServerServiceHandler(server)
	mux.Handle("/api"+path, http.StripPrefix("/api", handler))
	return mux
}

func serveAPI(t *testing.T, server getServer, path string, service http.Handler) *httptest.Server {
	t.Helper()
	mux := onlyServerService(server)
	mux.Handle("/api"+path, http.StripPrefix("/api", service))
	listening := httptest.NewServer(mux)
	t.Cleanup(listening.Close)
	return listening
}

type apiCall struct{ path, authorization string }

type recordingServer struct {
	*httptest.Server
	mu    sync.Mutex
	calls []apiCall
}

func (s *recordingServer) seen() []apiCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

func recordCalls(t *testing.T, next http.Handler) *recordingServer {
	t.Helper()
	server := &recordingServer{}
	server.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.mu.Lock()
		server.calls = append(server.calls, apiCall{r.URL.Path, r.Header.Get("Authorization")})
		server.mu.Unlock()
		next.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func serveServer(t *testing.T, server getServer) *recordingServer {
	t.Helper()
	return recordCalls(t, onlyServerService(server))
}

func useClientRevision(t *testing.T, client revision.Side) {
	t.Helper()
	before := clientRevision
	clientRevision = client
	t.Cleanup(func() { clientRevision = before })
}

func runWithToken(t *testing.T, url string, args ...string) (code int, stderr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	code = Execute(ctx, append(args, "--url", url, "--token", "operator"), strings.NewReader(""), &out, &errOut, "test")
	return code, errOut.String()
}

func TestACommandSaysWhichSideToUpdate(t *testing.T) {
	useClientRevision(t, revision.Side{Revision: 40, OldestAccepted: 30})
	const updateServer, updateClient = "update the server", "update the client"
	refuse := func(status int, contentType, body string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		})
	}
	served := func(server revision.Side) http.Handler { return onlyServerService(atRevision(server)) }
	for _, test := range []struct {
		name      string
		server    http.Handler
		says      string
		revisions []string
	}{
		{"a server that is too old", served(revision.Side{Revision: 20, OldestAccepted: 10}), updateServer, []string{"40", "20"}},
		{"a server that is too new", served(revision.Side{Revision: 60, OldestAccepted: 50}), updateClient, []string{"40", "60"}},
		{"a server from before the revision", refuse(http.StatusNotFound, "text/plain; charset=utf-8", "404 page not found\n"), updateServer, nil},
		{"a server that says the method is not implemented", refuse(http.StatusNotImplemented, "application/json", `{"code":"unimplemented","message":"no such method"}`), updateServer, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := recordCalls(t, test.server)
			code, stderr := runWithToken(t, server.URL, "reload")
			if code == 0 || !strings.Contains(stderr, test.says) || !strings.Contains(stderr, server.URL) {
				t.Fatalf("code = %d, stderr = %q; want a failure that names %s and says %q", code, stderr, server.URL, test.says)
			}
			for _, other := range []string{updateServer, updateClient, "could not reach"} {
				if other != test.says && strings.Contains(stderr, other) {
					t.Errorf("stderr = %q, want it to say only %q", stderr, test.says)
				}
			}
			rest := strings.ReplaceAll(stderr, server.URL, "")
			for _, number := range test.revisions {
				if !regexp.MustCompile(`\b` + number + `\b`).MatchString(rest) {
					t.Errorf("stderr = %q, want it to name revision %s", stderr, number)
				}
			}
		})
	}
}

func TestAServerThatDoesNotAnswerIsNotOneToUpdate(t *testing.T) {
	timeout := operatorCallTimeout
	operatorCallTimeout = 250 * time.Millisecond
	t.Cleanup(func() { operatorCallTimeout = timeout })
	stopped := httptest.NewServer(http.NotFoundHandler())
	stopped.Close()
	hung := recordCalls(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	restarting := recordCalls(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no server is up", http.StatusServiceUnavailable)
	}))
	for name, url := range map[string]string{"nothing listens": stopped.URL, "the server hangs": hung.URL, "a proxy has no server": restarting.URL} {
		t.Run(name, func(t *testing.T) {
			code, stderr := runWithToken(t, url, "reload")
			if code == 0 || !strings.Contains(stderr, "could not reach control plane at "+url) || strings.Contains(stderr, "update") {
				t.Fatalf("code = %d, stderr = %q; want it to say that it could not reach %s", code, stderr, url)
			}
		})
	}
	for name, server := range map[string]*recordingServer{"the server that hangs": hung, "the proxy": restarting} {
		if calls := server.seen(); len(calls) != 1 || calls[0].path != getServerPath {
			t.Errorf("%s got %v, want only the question for its revision", name, calls)
		}
	}
}

func TestEveryCommandAsksForTheRevisionBeforeItDoesAnything(t *testing.T) {
	clone := newBlamedClone(t)
	clone.commit("one")
	candidate := t.TempDir()
	writeConfigFile(t, candidate, "agents/implement.md", "---\nharness: claude\n---\nImplement.\n")
	writeConfigFile(t, candidate, "pipelines/default.yaml", "description: Default.\nsteps:\n  - name: work\n    agent: implement\n")
	useClientRevision(t, revision.Side{Revision: 40, OldestAccepted: 30})

	for name, args := range map[string][]string{
		"reload":       {"reload"},
		"blame":        {"blame", filepath.Join(clone.directory, "upload.go")},
		"eval start":   {"eval", "start", "--factory", candidate, "j_1"},
		"eval report":  {"eval", "report", "9c1e"},
		"eval compare": {"eval", "compare", "9c1e", "8b2d"},
	} {
		t.Run(name, func(t *testing.T) {
			server := serveServer(t, atRevision(revision.Side{Revision: 60, OldestAccepted: 50}))
			code, stderr := runWithToken(t, server.URL, args...)
			if code == 0 || !strings.Contains(stderr, "update the client") {
				t.Errorf("code = %d, stderr = %q; want it to say \"update the client\"", code, stderr)
			}
			if calls := server.seen(); !slices.Equal(calls, []apiCall{{path: getServerPath}}) {
				t.Errorf("the server got %+v, want one %s with no token", calls, getServerPath)
			}
		})
	}
}

func TestARefusedServerLeavesNoToken(t *testing.T) {
	t.Setenv("TSUNE_URL", "")
	t.Setenv("TSUNE_TOKEN", "")
	useClientRevision(t, revision.Side{Revision: 40, OldestAccepted: 30})
	directory := t.TempDir()
	databasePath := filepath.Join(directory, "jobs.db")
	options := &commandOptions{configPath: filepath.Join(directory, "config.yaml")}
	if err := os.WriteFile(options.configPath, []byte("server:\n  database: "+databasePath+"\ngithub:\n  handle: bot\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := serveServer(t, atRevision(revision.Side{Revision: 60, OldestAccepted: 50}))

	plane, err := dialControlPlane(t.Context(), options, server.URL, "", "reload")
	if err == nil {
		plane.close()
		t.Fatal("the client called a server that needs a newer client")
	}
	if !strings.Contains(err.Error(), "update the client") {
		t.Errorf("err = %v, want it to say \"update the client\"", err)
	}

	db, err := database.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var tokens int
	if err := db.Pool().QueryRowContext(t.Context(), `SELECT count(*) FROM tokens WHERE revoked_at IS NULL`).Scan(&tokens); err != nil || tokens != 0 {
		t.Fatalf("tokens that work = %d, err = %v; want none", tokens, err)
	}
}

func TestACommandWorksWithAServerThatItAccepts(t *testing.T) {
	useClientRevision(t, revision.Side{Revision: 40, OldestAccepted: 30})
	for name, server := range map[string]revision.Side{
		"the same revision":                      {Revision: 40, OldestAccepted: 30},
		"an older server":                        {Revision: 30, OldestAccepted: 10},
		"a newer server that accepts the client": {Revision: 60, OldestAccepted: 40},
	} {
		t.Run(name, func(t *testing.T) {
			path, handler := tsunev1connect.NewPipelineServiceHandler(reloads{})
			code, stderr := runWithToken(t, serveAPI(t, atRevision(server), path, handler).URL, "reload")
			if code != 0 || stderr != "" {
				t.Fatalf("code = %d, stderr = %q; want the reload to work and say nothing of revisions", code, stderr)
			}
		})
	}
}

type reloads struct {
	tsunev1connect.UnimplementedPipelineServiceHandler
}

func (reloads) Reload(_ context.Context, request *connect.Request[tsunev1.ReloadRequest]) (*connect.Response[tsunev1.ReloadResponse], error) {
	if request.Header().Get("Authorization") != "Bearer operator" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("no token"))
	}
	return connect.NewResponse(&tsunev1.ReloadResponse{}), nil
}
