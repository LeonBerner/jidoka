package forgejo

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/LeonBerner/tsune/internal/forge"
)

var tokenCalls = map[string]func(t *testing.T, api string) error{
	"a read": func(t *testing.T, api string) error {
		_, err := New(Options{Host: repo.Host, APIURL: api, Token: token, Handle: "tsune"}).PRByNumber(t.Context(), repo, 7)
		return err
	},
	"a write": func(t *testing.T, api string) error {
		return New(Options{Host: repo.Host, APIURL: api, Token: token, Handle: "tsune"}).Comment(t.Context(), repo, 7, "private-comment")
	},
	"a write of a step": func(t *testing.T, api string) error {
		return NewStep(api, token, http.DefaultTransport).Comment(t.Context(), repo, 7, "private-comment")
	},
}

func TestTheTokenStaysAtTheAddressOfTheForge(t *testing.T) {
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
			before := http.DefaultTransport
			http.DefaultTransport = server.Client().Transport
			t.Cleanup(func() { http.DefaultTransport = before })
			return server.URL
		},
	} {
		for what, call := range tokenCalls {
			for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
				t.Run(what+" "+where+" with "+http.StatusText(status), func(t *testing.T) {
					var calls atomic.Int32
					other := start(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						calls.Add(1)
						_, _ = io.WriteString(w, "{}")
					}))
					server := httptest.NewServer(http.RedirectHandler(other+"/private-page?state=private-state", status))
					t.Cleanup(server.Close)

					err := call(t, server.URL+"/api/v1")

					if err == nil || !strings.Contains(err.Error(), "it redirects to "+other) {
						t.Errorf("the error is %v, want it to say that it redirects to %s", err, other)
					}
					if err != nil && (strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), token)) {
						t.Errorf("the error %q shows more than the host", err)
					}
					if err != nil && !forge.IsTransient(err) {
						t.Errorf("the error %v is not transient, but the address can work again", err)
					}
					if calls.Load() != 0 {
						t.Errorf("%s got %d calls, want none", other, calls.Load())
					}
				})
			}
		}
	}
}

const renamedInForgejo11, renamedInLaterForgejo = http.StatusTemporaryRedirect, http.StatusMovedPermanently

func renamedRepository(t *testing.T, status int) (api string, comments *atomic.Int32) {
	t.Helper()
	comments = &atomic.Int32{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/repos/owner/app/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(r.URL.RequestURI(), "/owner/app/", "/owner/renamed/", 1), status)
	})
	mux.HandleFunc("/api/v1/repos/owner/renamed/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Authorization") != "token "+token:
			w.WriteHeader(http.StatusUnauthorized)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/issues/7/comments"):
			comments.Add(1)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, "{}")
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pulls/7"):
			_, _ = io.WriteString(w, `{"number":7,"state":"open"}`)
		default:
			_, _ = io.WriteString(w, "[]")
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL + "/api/v1", comments
}

func TestARenamedRepositoryIsStillRead(t *testing.T) {
	for _, status := range []int{renamedInForgejo11, renamedInLaterForgejo} {
		api, _ := renamedRepository(t, status)
		found, err := New(Options{Host: repo.Host, APIURL: api, Token: token, Handle: "tsune"}).PRByNumber(t.Context(), repo, 7)
		if err != nil || found == nil || found.Number != 7 {
			t.Errorf("with %d, PRByNumber = %+v, %v, want #7", status, found, err)
		}
	}
}

func TestAWriteToARenamedRepositoryIsMadeOrFails(t *testing.T) {
	for status, made := range map[int]int32{renamedInForgejo11: 1, renamedInLaterForgejo: 0} {
		api, comments := renamedRepository(t, status)
		err := NewStep(api, token, http.DefaultTransport).Comment(t.Context(), repo, 7, "text")
		if comments.Load() != made || (err == nil) != (made == 1) {
			t.Errorf("with %d, the repository has %d comments and the error is %v, want %d comments, and an error if there is none", status, comments.Load(), err, made)
		}
		if err != nil && (!strings.Contains(err.Error(), "redirect") || !forge.IsPermanent(err)) {
			t.Errorf("with %d, the error is %v, want a permanent one that names the redirect, because the old name stays wrong", status, err)
		}
	}
}
