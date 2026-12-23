package planetest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// GitHubToken is what the web page of GitHub gives for a sign-in. No answer and
// no log may hold it.
const GitHubToken = "gho_super_secret_ephemeral_token"

// GitHubAPI is the part of GitHub that Jidoka calls without gh: the sign-in, the
// lookup of accounts and the GitHub App.
type GitHubAPI struct {
	URL string

	mu       sync.Mutex
	verifier string
	user     map[string]any
	emails   []map[string]any
	accounts map[string]int64
	app      githubApp
}

// Email is one address of a GitHub account.
type Email struct {
	Address  string
	Verified bool
}

func NewGitHubAPI(t testing.TB) *GitHubAPI {
	t.Helper()
	g := &GitHubAPI{accounts: map[string]int64{}, app: githubApp{installed: map[string]bool{}, looks: map[string]int{}}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/oauth/access_token", g.exchangeCode)
	mux.HandleFunc("GET /user", g.withToken(func() any { return g.user }))
	mux.HandleFunc("GET /user/emails", g.withToken(func() any { return g.emails }))
	mux.HandleFunc("GET /users/{login}", g.account)
	g.mountApp(mux)
	web := httptest.NewServer(mux)
	t.Cleanup(web.Close)
	g.URL = web.URL
	return g
}

func (g *GitHubAPI) AddAccount(id int64, login string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.accounts[strings.ToLower(login)] = id
}

// SignsIn makes this account the one that signs in next. The first email is its
// primary one.
func (g *GitHubAPI) SignsIn(id int64, login string, emails ...Email) {
	g.AddAccount(id, login)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.user = map[string]any{"id": id, "login": login, "name": login, "avatar_url": "https://avatars.githubusercontent.com/u/1", "email": "unverified-profile-email@evil.example"}
	g.emails = nil
	for i, email := range emails {
		g.emails = append(g.emails, map[string]any{"email": email.Address, "primary": i == 0, "verified": email.Verified})
	}
}

// Verifier is the PKCE verifier of the last sign-in.
func (g *GitHubAPI) Verifier() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.verifier
}

func (g *GitHubAPI) exchangeCode(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.verifier = r.FormValue("code_verifier")
	g.mu.Unlock()
	answer(w, http.StatusOK, map[string]string{"access_token": GitHubToken})
}

func (g *GitHubAPI) withToken(read func() any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+GitHubToken {
			answer(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
			return
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		answer(w, http.StatusOK, read())
	}
}

func (g *GitHubAPI) account(w http.ResponseWriter, r *http.Request) {
	login := r.PathValue("login")
	g.mu.Lock()
	id, known := g.accounts[strings.ToLower(login)]
	g.mu.Unlock()
	if !known {
		answer(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	answer(w, http.StatusOK, map[string]any{"id": id, "login": login})
}

func answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
