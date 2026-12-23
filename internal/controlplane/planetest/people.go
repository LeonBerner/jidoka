package planetest

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/LeonBerner/jidoka/internal/identity"
)

// SessionCookie holds a session when the control plane serves plain HTTP.
const SessionCookie = "jidoka_session"

// Person is a member of the team who is signed in to the web app.
type Person struct {
	*Client
	User   identity.User
	Cookie *http.Cookie
}

// Team is a team of three, with the GitHub accounts 1, 2 and 3.
type Team struct{ Admin, Member, Viewer *Person }

// NewTeam signs boss, dev and obs in. The fake gh knows their accounts.
func (p *Plane) NewTeam(t testing.TB) Team {
	t.Helper()
	joined, err := p.Stores.Identity.ResolveGitHubLogin(t.Context(), identity.GitHubProfile{ID: "1", Login: "boss"}, "github-id:1", "")
	if err != nil {
		t.Fatal(err)
	}
	p.GitHub.SetAccount(1, "boss")
	return Team{
		Admin:  p.signIn(t, joined.User),
		Member: p.join(t, joined.User, 2, "dev", identity.UserRoleMember),
		Viewer: p.join(t, joined.User, 3, "obs", identity.UserRoleViewer),
	}
}

func (p *Plane) join(t testing.TB, inviter identity.User, account int64, login, role string) *Person {
	t.Helper()
	id := strconv.FormatInt(account, 10)
	invite, _, err := p.Stores.Identity.CreateInvite(t.Context(), role, identity.GitHubAccount{ID: id, Login: login}, "", inviter.ID)
	if err != nil {
		t.Fatal(err)
	}
	joined, err := p.Stores.Identity.ResolveGitHubLogin(t.Context(), identity.GitHubProfile{ID: id, Login: login}, "", invite.ID)
	if err != nil {
		t.Fatal(err)
	}
	p.GitHub.SetAccount(account, login)
	return p.signIn(t, joined.User)
}

func (p *Plane) signIn(t testing.TB, user identity.User) *Person {
	t.Helper()
	secret, _, err := p.Stores.Identity.CreateUserSession(t.Context(), user.ID, "test", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: SessionCookie, Value: secret}
	return &Person{Client: p.WithSession(cookie), User: user, Cookie: cookie}
}

// SignIn signs a browser in with an operator token.
func (p *Plane) SignIn(t testing.TB, token string) *Client {
	t.Helper()
	answer := p.Anyone().Post(t, "/api/jidoka.v1.IdentityService/SignIn", map[string]string{"token": token})
	for _, cookie := range (&http.Response{Header: answer.Header}).Cookies() {
		if cookie.Name == SessionCookie {
			return p.WithSession(cookie)
		}
	}
	t.Fatalf("sign in = %d: %s, want a session cookie", answer.Status, answer.Body)
	return nil
}

// TokenOf gives a person an operator token with this scope, as a token of
// their laptop.
func (p *Plane) TokenOf(t testing.TB, person *Person, scope string) *Client {
	t.Helper()
	return p.token(t, person.User.GitHubLogin()+"-laptop", scope, identity.Maker{UserID: person.User.ID})
}

// HostToken gives an operator token with this scope, made on the host.
func (p *Plane) HostToken(t testing.TB, name, scope string) *Client {
	t.Helper()
	return p.token(t, name, scope, identity.Maker{})
}

func (p *Plane) token(t testing.TB, name, scope string, maker identity.Maker) *Client {
	t.Helper()
	secret, err := p.Stores.Identity.CreateScopedToken(t.Context(), name, identity.RoleOperator, scope, maker)
	if err != nil {
		t.Fatal(err)
	}
	return p.WithToken(secret)
}
