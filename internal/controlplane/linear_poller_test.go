package controlplane_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
)

type fakeLinear struct {
	URL string

	mu      sync.Mutex
	signIns []string
	tokens  []string
}

func newLinear(t *testing.T) *fakeLinear {
	t.Helper()
	linear := &fakeLinear{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		linear.mu.Lock()
		defer linear.mu.Unlock()
		linear.signIns = append(linear.signIns, r.FormValue("client_id")+" "+r.FormValue("client_secret"))
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "from-the-credentials", "expires_in": 3600})
	})
	mux.HandleFunc("POST /graphql", func(w http.ResponseWriter, r *http.Request) {
		linear.mu.Lock()
		defer linear.mu.Unlock()
		linear.tokens = append(linear.tokens, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"data":{"issues":{"nodes":[],"pageInfo":{}},"comments":{"nodes":[],"pageInfo":{}}}}`))
	})
	web := httptest.NewServer(mux)
	t.Cleanup(web.Close)
	linear.URL = web.URL
	return linear
}

func (l *fakeLinear) asked(t *testing.T, authorization string) {
	t.Helper()
	l.got(t, &l.tokens, authorization)
}

func (l *fakeLinear) signedIn(t *testing.T, credentials string) {
	t.Helper()
	l.got(t, &l.signIns, credentials)
}

func (l *fakeLinear) got(t *testing.T, received *[]string, want string) {
	t.Helper()
	for deadline := time.Now().Add(soon); ; time.Sleep(5 * time.Millisecond) {
		l.mu.Lock()
		values := slices.Clone(*received)
		l.mu.Unlock()
		if slices.Contains(values, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Linear got %q, want %q", values, want)
		}
	}
}

func TestLinearSignsInWithTheCredentialsItWasGiven(t *testing.T) {
	for _, test := range []struct {
		name                    string
		token, client, secret   string
		authorization, signedIn string
	}{
		{name: "a fixed token", token: "lin_api_key", authorization: "lin_api_key"},
		{name: "client credentials", client: "client-id", secret: "client-secret", authorization: "Bearer from-the-credentials", signedIn: "client-id client-secret"},
	} {
		t.Run(test.name, func(t *testing.T) {
			linear := newLinear(t)
			planetest.Start(t, planetest.Options{LinearURL: linear.URL, Intervals: controlplane.Intervals{Sources: 20 * time.Millisecond}, Config: func(settings *config.Config) {
				onLinear(nil, map[string]string{"ENG": "owner/jidoka"})(settings)
				settings.Linear.Token, settings.Linear.ClientID, settings.Linear.ClientSecret = test.token, test.client, test.secret
			}})
			linear.asked(t, test.authorization)
			linear.mu.Lock()
			defer linear.mu.Unlock()
			if slices.ContainsFunc(linear.tokens, func(token string) bool { return token != test.authorization }) {
				t.Fatalf("Linear was asked with %q, want only %q", linear.tokens, test.authorization)
			}
			if test.signedIn == "" && len(linear.signIns) != 0 || test.signedIn != "" && !slices.Equal(linear.signIns, []string{test.signedIn}) {
				t.Fatalf("Jidoka signed in as %q, want %q once", linear.signIns, test.signedIn)
			}
		})
	}
}
