package forgejo

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/forge"
)

func TestReadThroughPassesOnOnlyReadsOfTheRepository(t *testing.T) {
	var got *http.Request
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r }))
	t.Cleanup(server.Close)
	host := New(Options{Host: "forgejo.test", APIURL: server.URL + "/api/v1", Token: token, Handle: "jidoka"})
	fetch := url.Values{"service": {"git-upload-pack"}}
	for _, test := range []struct {
		git          bool
		method, path string
		query        url.Values
		want         string
	}{
		{false, "GET", "", nil, "/api/v1/repos/owner/app"},
		{false, "GET", "pulls", url.Values{"state": {"open"}}, "/api/v1/repos/owner/app/pulls?state=open"},
		{false, "GET", "pulls/3/files", nil, "/api/v1/repos/owner/app/pulls/3/files"},
		{false, "GET", "branches/feature/x", nil, "/api/v1/repos/owner/app/branches/feature/x"},
		{false, "GET", "contents/a b?.go", nil, "/api/v1/repos/owner/app/contents/a%20b%3F.go"},
		{true, "GET", "info/refs", fetch, "/owner/app.git/info/refs?service=git-upload-pack"},
		{true, "POST", "git-upload-pack", nil, "/owner/app.git/git-upload-pack"},

		{false, "POST", "pulls", nil, ""},
		{false, "DELETE", "branches/main", nil, ""},
		{false, "HEAD", "pulls", nil, ""},
		{false, "GET", "contents/../../other", nil, ""},
		{false, "GET", "contents/..\\other", nil, ""},
		{false, "GET", "contents//x", nil, ""},
		{false, "GET", "contents/", nil, ""},
		{false, "GET", "issues/3/timeline", nil, ""},
		{false, "GET", "issues/3/dependencies", nil, ""},
		{false, "GET", "releases", nil, ""},
		{false, "GET", "hooks", nil, ""},
		{false, "GET", "keys", nil, ""},
		{false, "GET", "actions/secrets", nil, ""},
		{false, "GET", "collaborators", nil, ""},
		{false, "GET", "forks", nil, ""},
		{false, "GET", "pulls", url.Values{"sudo": {"owner"}}, ""},
		{false, "GET", "pulls", url.Values{"Access_Token": {"x"}}, ""},
		{true, "GET", "info/refs", url.Values{"service": {"git-receive-pack"}}, ""},
		{true, "GET", "info/refs", url.Values{"service": {"git-upload-pack", "git-receive-pack"}}, ""},
		{true, "GET", "info/refs", nil, ""},
		{true, "GET", "HEAD", nil, ""},
		{true, "POST", "git-receive-pack", nil, ""},
		{true, "POST", "info/lfs/objects/batch", nil, ""},
	} {
		got = nil
		answer, err := host.ReadThrough(t.Context(), repo, forge.Read{Git: test.git, Method: test.method, Path: test.path, Query: test.query, Body: strings.NewReader("wants"),
			Header: http.Header{"Authorization": {"Bearer mch_agent"}, "Sudo": {"owner"}, "Cookie": {"x=y"}, "Git-Protocol": {"version=2"}}})
		name := test.method + " " + test.path + "?" + test.query.Encode()
		if test.want == "" {
			if !errors.Is(err, forge.ErrNotARead) || got != nil {
				t.Errorf("%s: err = %v, sent = %v; want a refusal that Forgejo never sees", name, err, got != nil)
			}
			continue
		}
		if err != nil || got.RequestURI != test.want {
			t.Errorf("%s: err = %v, sent = %+v; want %s", name, err, got, test.want)
			continue
		}
		answer.Body.Close()
		if got.Header.Get("Sudo") != "" || got.Header.Get("Cookie") != "" || got.Header.Get("Git-Protocol") != "version=2" || strings.Contains(got.Header.Get("Authorization"), "mch_agent") {
			t.Errorf("%s: headers = %v", name, got.Header)
		}
	}
}

func TestReadThroughFollowsNoRedirectAndHidesARefusalOfTheBot(t *testing.T) {
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "/api/v1/repos/owner/other")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "the bot token is bad")
	}))
	t.Cleanup(server.Close)
	host := New(Options{Host: "forgejo.test", APIURL: server.URL + "/api/v1", Token: token, Handle: "jidoka"})
	for _, status = range []int{301, 302, 307, 401, 403, 500, 502} {
		if _, err := host.ReadThrough(t.Context(), repo, forge.Read{Method: "GET"}); err == nil || strings.Contains(err.Error(), "bot token") {
			t.Errorf("%d: err = %v", status, err)
		}
	}
	for _, status = range []int{200, 304, 404} {
		answer, err := host.ReadThrough(t.Context(), repo, forge.Read{Method: "GET"})
		if err != nil || answer.StatusCode != status {
			t.Errorf("%d: answer = %v, err = %v", status, answer, err)
			continue
		}
		answer.Body.Close()
	}
}
