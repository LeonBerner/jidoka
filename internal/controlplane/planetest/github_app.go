package planetest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
)

// AppSlug is the name of the GitHub App in its address on github.com.
const AppSlug = "jidokaagent"

// AppToken is what the GitHub App gives for a repository.
const AppToken = "ghs_for_a_step"

// appKey is one key for the whole test process, because a new one takes long.
var appKey = sync.OnceValues(func() ([]byte, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), nil
})

type githubApp struct {
	refusal   string
	installed map[string]bool
	looks     map[string]int
	meeting   *meeting
}

// meeting holds each look at an installation until enough of them are there, or
// until the limit.
type meeting struct {
	limit   time.Duration
	missing int
	all     chan struct{}
}

// App makes the GitHub App answer, and installs it on these repositories. The
// result is for github.app in the config.
func (g *GitHubAPI) App(t testing.TB, repositories ...string) *config.GitHubApp {
	t.Helper()
	key, err := appKey()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "app.pem")
	if err := os.WriteFile(path, key, 0o600); err != nil {
		t.Fatal(err)
	}
	g.AddAccount(1, AppSlug+"[bot]")
	for _, repository := range repositories {
		g.Install(repository, true)
	}
	return &config.GitHubApp{ID: 7, PrivateKeyFile: path}
}

// Install puts the app on a repository, or takes it away.
func (g *GitHubAPI) Install(repository string, on bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.app.installed[strings.ToLower(repository)] = on
}

// RefuseApp makes GitHub refuse to say who the app is. No message ends it.
func (g *GitHubAPI) RefuseApp(message string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.app.refusal = message
}

// Looks counts how often Jidoka asked whether the app is on a repository.
func (g *GitHubAPI) Looks(repository string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.app.looks[strings.ToLower(repository)]
}

// Meet holds each look at an installation until count of them wait at the same
// time. The result says whether they did.
func (g *GitHubAPI) Meet(count int) (met func() bool) {
	held := &meeting{limit: 2 * time.Second, missing: count, all: make(chan struct{})}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.app.meeting = held
	return func() bool {
		select {
		case <-held.all:
			return true
		default:
			return false
		}
	}
}

// Hold holds each look at an installation until the test calls release.
func (g *GitHubAPI) Hold() (release func()) {
	held := &meeting{limit: time.Minute, all: make(chan struct{})}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.app.meeting = held
	return sync.OnceFunc(func() { close(held.all) })
}

func (g *GitHubAPI) mountApp(mux *http.ServeMux) {
	mux.HandleFunc("GET /app", asApp(func(w http.ResponseWriter, _ *http.Request) {
		g.mu.Lock()
		refusal := g.app.refusal
		g.mu.Unlock()
		if refusal != "" {
			answer(w, http.StatusUnauthorized, map[string]string{"message": refusal})
			return
		}
		answer(w, http.StatusOK, map[string]any{"id": 7, "slug": AppSlug})
	}))
	mux.HandleFunc("GET /repos/{owner}/{name}/installation", asApp(g.installation))
	mux.HandleFunc("POST /app/installations/{id}/access_tokens", asApp(func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusCreated, map[string]any{"token": AppToken, "expires_at": time.Now().Add(time.Hour).UTC()})
	}))
}

func asApp(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); !bearer || strings.Count(token, ".") != 2 {
			answer(w, http.StatusUnauthorized, map[string]string{"message": "A JSON web token could not be decoded"})
			return
		}
		next(w, r)
	}
}

func (g *GitHubAPI) installation(w http.ResponseWriter, r *http.Request) {
	repository := strings.ToLower(r.PathValue("owner") + "/" + r.PathValue("name"))
	g.mu.Lock()
	g.app.looks[repository]++
	installed, held := g.app.installed[repository], g.app.meeting
	if held != nil {
		if held.missing--; held.missing == 0 {
			close(held.all)
		}
	}
	g.mu.Unlock()
	if held != nil {
		select {
		case <-held.all:
		case <-time.After(held.limit):
		case <-r.Context().Done():
		}
	}
	if !installed {
		answer(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	answer(w, http.StatusOK, map[string]any{"id": 11})
}
