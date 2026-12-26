package controlplane_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
)

func TestTheSecretsOfASignInStayAtTheAddressOfGitHub(t *testing.T) {
	for where, host := range map[string]string{"another port": "127.0.0.1", "another host": "localhost"} {
		for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			t.Run(where+" with "+http.StatusText(status), func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
				defer server.Close()
				redirects := httptest.NewServer(http.RedirectHandler(strings.Replace(server.URL, "127.0.0.1", host, 1)+"/elsewhere", status))
				defer redirects.Close()
				github := &planetest.GitHubAPI{URL: redirects.URL}
				p := planetest.Start(t, planetest.Options{GitHubAPI: github, Config: func(settings *config.Config) {
					settings.Server.PublicURL = publicURL
					settings.Auth.GitHub.Enabled = true
					settings.Auth.GitHub.ClientID, settings.Auth.GitHub.ClientSecret = "gh-client-id", "gh-client-secret"
				}})
				browser, query := startGitHubSignIn(t, p, github, "", nil)

				answer := browser.Get(t, "/auth/github/callback?code=code123&state="+url.QueryEscape(query.Get("state")))

				if answer.Status != http.StatusFound || answer.Header.Get("Location") != "/#/sign-in?error=oauth_failed" || sessionIn(answer.Header) != nil {
					t.Errorf("the sign-in = %d, Location = %q, want a failed one", answer.Status, answer.Header.Get("Location"))
				}
				if calls.Load() != 0 {
					t.Errorf("the other server got %d calls, want none", calls.Load())
				}
			})
		}
	}
}
