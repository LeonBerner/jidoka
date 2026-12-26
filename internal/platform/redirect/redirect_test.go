package redirect

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func request(t *testing.T, method, address string) *http.Request {
	t.Helper()
	made, err := http.NewRequestWithContext(t.Context(), method, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	return made
}

func TestAClientWithACredentialStaysAtItsAddress(t *testing.T) {
	const from = "https://forge.example:8443/api/private-path"
	for name, test := range map[string]struct {
		method string
		path   []string
		names  string
	}{
		"another page at the address":              {http.MethodGet, []string{"https://forge.example:8443/api/new-name"}, ""},
		"another port":                             {http.MethodGet, []string{"https://forge.example:9443/api/private-path"}, "https://forge.example:9443"},
		"the default port":                         {http.MethodGet, []string{"https://forge.example/api/private-path"}, "https://forge.example"},
		"another host":                             {http.MethodGet, []string{"https://other.example:8443/api/private-path"}, "https://other.example:8443"},
		"a host below it":                          {http.MethodGet, []string{"https://a.forge.example:8443/api/private-path"}, "https://a.forge.example:8443"},
		"another scheme":                           {http.MethodGet, []string{"http://forge.example:8443/api/private-path"}, "http://forge.example:8443"},
		"another host after a page at the address": {http.MethodGet, []string{"https://forge.example:8443/api/new-name", "https://other.example/api"}, "https://other.example"},
		"a write that stays a write":               {http.MethodPost, []string{"https://forge.example:8443/api/new-name"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			before := []*http.Request{request(t, test.method, from)}
			var err error
			for i, to := range test.path {
				next := request(t, test.method, strings.Replace(to, "://", "://private-user:private-password@", 1)+"?state=private-state")
				err = WithinAddress(next, before)
				if last := i == len(test.path)-1; !last && err != nil {
					t.Fatalf("the redirect to %s is refused: %v", to, err)
				}
				before = append(before, next)
			}
			if test.names == "" {
				if err != nil {
					t.Fatalf("the redirect is refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "it redirects to "+test.names) {
				t.Fatalf("the error is %v, want it to say that it redirects to %s", err, test.names)
			}
			if strings.Contains(err.Error(), "private") {
				t.Errorf("the error %q shows more than the host", err)
			}
		})
	}
}

func TestAWriteNeverBecomesARead(t *testing.T) {
	const from, to = "https://forge.example/api/old-name", "https://forge.example/api/new-name"
	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodPut, http.MethodDelete} {
		if err := WithinAddress(request(t, http.MethodGet, to), []*http.Request{request(t, method, from)}); err == nil || !strings.Contains(err.Error(), "redirect") {
			t.Errorf("a %s that becomes a GET: the error is %v, want a refusal of the redirect", method, err)
		}
	}
}

func TestACircleOfRedirectsEnds(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls++; calls > 100 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client := &http.Client{CheckRedirect: WithinAddress}
	response, err := client.Do(request(t, http.MethodGet, server.URL+"/again"))
	if err == nil {
		response.Body.Close()
	}
	if err == nil || calls > 20 {
		t.Fatalf("the client made %d calls with the error %v, want an error after a few", calls, err)
	}
}
