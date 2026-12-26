package sources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type countingTransport struct{ calls int }

func (c *countingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	c.calls++
	return http.DefaultTransport.RoundTrip(request)
}

func TestTheClientSecretStaysAtTheAddressOfLinear(t *testing.T) {
	for where, host := range map[string]string{"another port": "127.0.0.1", "another host": "localhost"} {
		for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			t.Run(where+" with "+http.StatusText(status), func(t *testing.T) {
				tokens := &fakeTokens{expiresIn: 3600}
				server := httptest.NewServer(tokens)
				defer server.Close()
				other := strings.Replace(server.URL, "127.0.0.1", host, 1)
				linear := httptest.NewServer(http.RedirectHandler(other+"/private-page", status))
				defer linear.Close()

				_, err := (&LinearCredentials{ClientID: "client-id", ClientSecret: "private-secret", Endpoint: linear.URL}).Token(t.Context())

				if err == nil || !strings.Contains(err.Error(), "it redirects to "+other) || strings.Contains(err.Error(), "private") {
					t.Errorf("the error is %v, want it to name %s, and no path and no secret", err, other)
				}
				if tokens.count() != 0 {
					t.Errorf("%s got the client secret", other)
				}
			})
		}
	}
}

func TestTheLinearCredentialsUseTheClientOfTheirCaller(t *testing.T) {
	tokens := &fakeTokens{expiresIn: 3600}
	server := httptest.NewServer(tokens)
	defer server.Close()

	t.Run("its transport", func(t *testing.T) {
		transport := &countingTransport{}
		token, err := (&LinearCredentials{Endpoint: server.URL, Client: &http.Client{Transport: transport}}).Token(t.Context())
		if err != nil || token == "" || transport.calls != 1 {
			t.Fatalf("the token is %q after %d calls of the transport, with the error %v", token, transport.calls, err)
		}
	})

	t.Run("its timeout", func(t *testing.T) {
		release := make(chan struct{})
		silent := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
		defer silent.Close()
		defer close(release)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		_, err := (&LinearCredentials{Endpoint: silent.URL, Client: &http.Client{Timeout: 50 * time.Millisecond}}).Token(ctx)
		if err == nil || ctx.Err() != nil {
			t.Fatalf("the error is %v, want the timeout of the client to end the call", err)
		}
	})

	t.Run("with the rule for redirects", func(t *testing.T) {
		before := tokens.count()
		linear := httptest.NewServer(http.RedirectHandler(server.URL+"/private-page", http.StatusTemporaryRedirect))
		defer linear.Close()
		transport := &countingTransport{}
		client := &http.Client{Transport: transport}
		_, err := (&LinearCredentials{ClientSecret: "private-secret", Endpoint: linear.URL, Client: client}).Token(t.Context())
		if err == nil || !strings.Contains(err.Error(), "it redirects to "+server.URL) || strings.Contains(err.Error(), "private") {
			t.Errorf("the error is %v, want it to name %s, and no path and no secret", err, server.URL)
		}
		if transport.calls != 1 || tokens.count() != before {
			t.Errorf("the transport made %d calls, want only the first", transport.calls)
		}
		if client.CheckRedirect != nil {
			t.Error("the client of the caller was changed")
		}
	})
}
