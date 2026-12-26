package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
)

func recordsCalls(calls *[]string) http.Handler {
	return http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		*calls = append(*calls, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
	})
}

func TestACommandFollowsNoRedirect(t *testing.T) {
	for where, start := range map[string]func(t *testing.T, handler http.Handler) (address string){
		"to another port": func(t *testing.T, handler http.Handler) string {
			server := httptest.NewServer(handler)
			t.Cleanup(server.Close)
			return server.URL
		},
		"to another host": func(t *testing.T, handler http.Handler) string {
			server := httptest.NewServer(handler)
			t.Cleanup(server.Close)
			return strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
		},
		"from http to https": func(t *testing.T, handler http.Handler) string {
			server := httptest.NewTLSServer(handler)
			t.Cleanup(server.Close)
			useTransport(t, server.Client().Transport)
			return server.URL
		},
	} {
		for what, call := range map[string]func(t *testing.T, plane controlPlane) error{
			"a call": func(t *testing.T, plane controlPlane) error {
				client := newClient(plane, 20*time.Second, tsunev1connect.NewJobServiceClient)
				_, err := client.GetJob(t.Context(), connect.NewRequest(&tsunev1.GetJobRequest{JobId: jobID}))
				return err
			},
			"a stream": func(t *testing.T, plane controlPlane) error {
				client := newClient(plane, 20*time.Second, tsunev1connect.NewJobServiceClient)
				stream, err := client.WatchJobs(t.Context(), connect.NewRequest(&tsunev1.WatchJobsRequest{}))
				if err != nil {
					return err
				}
				defer stream.Close()
				stream.Receive()
				return stream.Err()
			},
			"the check of the revision": func(t *testing.T, plane controlPlane) error {
				return plane.checkRevision(t.Context(), anyRevision)
			},
		} {
			for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
				t.Run(what+" "+where+" with "+http.StatusText(status), func(t *testing.T) {
					var calls []string
					other := start(t, recordsCalls(&calls))
					server := httptest.NewServer(http.RedirectHandler(other+"/elsewhere", status))
					defer server.Close()

					err := call(t, controlPlane{url: server.URL, token: secretToken})
					if kind, _ := canWorkLater(err); err == nil || kind != unreachable {
						t.Fatalf("the error is %v, want one of the kind %q", err, unreachable.name)
					}
					for _, want := range []string{server.URL, "it redirects to " + other, "If your control plane is at that address"} {
						if !strings.Contains(err.Error(), want) {
							t.Errorf("the error is %q, want it to say %q", err, want)
						}
					}
					if strings.Contains(err.Error(), secretToken) {
						t.Errorf("the error %q shows the token", err)
					}
					if len(calls) != 0 {
						t.Errorf("%s got the calls %q, want none", other, calls)
					}
				})
			}
		}
	}
}

func TestTheErrorOfARedirectSaysWhatToDoNextAndShowsNoSecretOfTheAddress(t *testing.T) {
	const page = "/private-page?state=private-state"
	other := httptestServer(t, http.NotFoundHandler())
	const ownAddress = "give its full URL with --url or TSUNE_URL"
	for name, test := range map[string]struct {
		location       string
		says           string
		namesTheOption bool
	}{
		"to another address": {strings.Replace(other, "http://", "http://private-user:private-password@", 1) + page, "it redirects to " + other + ",", true},
		"on the same host":   {page, "follows no redirect", false},
	} {
		t.Run(name, func(t *testing.T) {
			clearServerVariables(t)
			url := httptestServer(t, http.RedirectHandler(test.location, http.StatusFound))
			call := []string{"job", "list", "--url", url, "--token", secretToken}

			text := runCommand(t, call...)

			requireTextError(t, text, 5)
			for _, said := range []string{text.stderr, requireError(t, runCommand(t, append(call, "--json")...), 5, "unreachable")} {
				if !strings.Contains(said, test.says) || !strings.Contains(said, "sign-in") {
					t.Errorf("the command says %q, want %q and a word about a sign-in", said, test.says)
				}
				if strings.Contains(said, ownAddress) != test.namesTheOption {
					t.Errorf("the command says %q, want the advice to give another address: %t", said, test.namesTheOption)
				}
				for _, private := range []string{"private", secretToken} {
					if strings.Contains(said, private) {
						t.Errorf("the command says %q, which shows %q", said, private)
					}
				}
			}
		})
	}
}

func TestTheForgeCommandsFollowNoRedirect(t *testing.T) {
	for name, test := range map[string]struct {
		stdin, stdout string
		args          []string
	}{
		"token":      {"", "", []string{"token", "--repo", "owner/repo"}},
		"credential": {"protocol=https\nhost=github.com\npath=owner/repo.git\n\n", "quit=1\n", []string{"credential", "get"}},
	} {
		t.Run(name, func(t *testing.T) {
			clearServerVariables(t)
			t.Setenv(tokenEnv, secretToken)
			var calls []string
			other := httptestServer(t, recordsCalls(&calls))
			url := httptestServer(t, http.RedirectHandler(other+"/elsewhere", http.StatusTemporaryRedirect))

			code, stdout, stderr := runForge(t, test.stdin, append(test.args, "--url", url)...)

			if code == 0 || stdout != test.stdout || !strings.Contains(stderr, "it redirects to "+other) || strings.Contains(stderr, secretToken) {
				t.Errorf("code = %d, stdout = %q, stderr = %q, want a refusal that names %s", code, stdout, stderr, other)
			}
			if len(calls) != 0 {
				t.Errorf("%s got the calls %q, want none", other, calls)
			}
		})
	}
}
