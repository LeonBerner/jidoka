package forgejo

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/forge"
)

func units(code, issues, pulls string) map[string]string {
	return map[string]string{"repo.code": code, "repo.issues": issues, "repo.pulls": pulls}
}

func TestPermissionNeverAsksWhatOnlyAnAdminMayAsk(t *testing.T) {
	server, app := newServer(t)
	alice := server.AddAccount("alice")
	server.Update(func() { app.Collaborators = map[int64]string{alice: "admin"} })
	got, err := newForge(server).Permission(t.Context(), repo, forge.Account{ID: strconv.FormatInt(alice, 10), Login: "alice"})
	if err != nil || got != forge.PermissionWrite {
		t.Fatalf("Permission of an admin = %q, %v; want write", got, err)
	}
	for _, call := range server.Calls() {
		if strings.Contains(call, "/permission") {
			t.Errorf("asked %s, which Forgejo answers only to an admin", call)
		}
	}
}

func TestPermissionToWriteIsToWriteCode(t *testing.T) {
	server, app := newServer(t)
	people := map[string]int64{}
	for _, login := range []string{"jidoka", "owner", "dev", "lead", "triager", "reader", "given", "outsider"} {
		people[login] = server.AddAccount(login)
	}
	in := func(logins ...string) (ids []int64) {
		for _, login := range logins {
			ids = append(ids, people[login])
		}
		return ids
	}
	server.Update(func() {
		app.Private = true
		app.Collaborators = map[int64]string{people["given"]: "write"}
		app.Teams = []fakeforgejo.Team{
			{ID: 1, Name: "Owners", Units: units("owner", "owner", "owner"), Members: in("owner")},
			{ID: 2, Name: "devs", Units: units("write", "read", "read"), Members: in("jidoka", "dev", "lead")},
			{ID: 3, Name: "triage", Units: units("none", "write", "none"), Members: in("jidoka", "triager")},
			{ID: 4, Name: "readers", Units: units("read", "read", "read"), Members: in("jidoka", "reader", "lead")},
			{ID: 5, Name: "wiki", Units: units("none", "read", "none"), Members: in("outsider")},
		}
	})
	f := newForge(server)
	for login, want := range map[string]forge.Permission{
		"owner": forge.PermissionWrite, "dev": forge.PermissionWrite, "lead": forge.PermissionWrite, "given": forge.PermissionWrite,
		"triager": forge.PermissionRead, "reader": forge.PermissionRead, "outsider": forge.PermissionRead,
	} {
		got, err := f.Permission(t.Context(), repo, forge.Account{ID: strconv.FormatInt(people[login], 10), Login: login})
		if err != nil || got != want {
			t.Errorf("Permission of %s = %q, %v; want %q", login, got, err, want)
		}
	}
}

func TestReadsAllNeedsTheCodeAndNotOnlyTheIssues(t *testing.T) {
	server, app := newServer(t)
	people := map[string]int64{}
	for _, login := range []string{"jidoka", "owner", "reader", "triager", "both", "given", "hidden", "outsider"} {
		people[login] = server.AddAccount(login)
	}
	in := func(logins ...string) (ids []int64) {
		for _, login := range logins {
			ids = append(ids, people[login])
		}
		return ids
	}
	server.Update(func() {
		app.Private = true
		app.Collaborators = map[int64]string{people["given"]: "read"}
		app.Teams = []fakeforgejo.Team{
			{ID: 1, Name: "Owners", Units: units("owner", "owner", "owner"), Members: in("owner")},
			{ID: 2, Name: "triage", Units: units("none", "write", "read"), Members: in("jidoka", "triager", "both")},
			{ID: 3, Name: "readers", Units: units("read", "read", "read"), Members: in("jidoka", "reader", "both")},
			{ID: 4, Name: "nothing", Units: units("none", "none", "none"), Members: in("outsider")},
		}
	})
	asks := func(login string) (bool, error) {
		return newForge(server).ReadsAll(t.Context(), repo, forge.Account{ID: strconv.FormatInt(people[login], 10), Login: login})
	}
	for login, want := range map[string]bool{"owner": true, "reader": true, "both": true, "given": true, "triager": false, "outsider": false} {
		if may, err := asks(login); err != nil || may != want {
			t.Errorf("ReadsAll of %s = %v, %v; want %v", login, may, err, want)
		}
	}
	if may, err := newForge(server).Reads(t.Context(), repo, forge.Account{ID: strconv.FormatInt(people["triager"], 10)}); err != nil || !may {
		t.Fatalf("Reads of the triager = %v, %v; want yes, or this test shows nothing", may, err)
	}
	server.Update(func() {
		app.Teams = append(app.Teams, fakeforgejo.Team{ID: 5, Name: "planners", Units: units("none", "read", "none"), Members: in("hidden")})
	})
	for login, want := range map[string]bool{"hidden": false, "given": false, "reader": true} {
		may, err := asks(login)
		if may != want || want == forge.IsPermanent(err) || !want && !strings.Contains(err.Error(), "team planners: add jidoka to that team") {
			t.Errorf("ReadsAll of %s with a hidden team = %v, %v; want %v", login, may, err, want)
		}
	}
}

func TestPermissionFailsWhileATeamThatMattersIsHidden(t *testing.T) {
	server, app := newServer(t)
	dev, outsider := server.AddAccount("dev"), server.AddAccount("outsider")
	server.Update(func() {
		app.Teams = []fakeforgejo.Team{
			{ID: 1, Name: "devs", Units: units("write", "write", "write"), Members: []int64{dev}},
			{ID: 2, Name: "readers", Units: units("read", "read", "read")},
		}
	})
	permission := func(id int64) (forge.Permission, error) {
		return newForge(server).Permission(t.Context(), repo, forge.Account{ID: strconv.FormatInt(id, 10)})
	}
	got, err := permission(dev)
	if !forge.IsPermanent(err) || got != "" || !strings.Contains(err.Error(), "team readers: add jidoka to that team on forgejo.test") {
		t.Fatalf("Permission = %q, %v; want a permanent failure that says how to fix it", got, err)
	}
	if got, err := permission(outsider); err != nil || got != forge.PermissionRead {
		t.Fatalf("Permission of an outsider on a public repository = %q, %v; want read", got, err)
	}
	server.Update(func() { app.Teams[1].Members = []int64{fakeforgejo.UserID("jidoka")} })
	if got, err := permission(dev); err != nil || got != forge.PermissionWrite {
		t.Fatalf("Permission once jidoka is in the team = %q, %v; want write", got, err)
	}
	server.Fail(http.MethodGet, "/teams/2/members", http.StatusBadGateway, "", 1)
	if got, err := permission(dev); !forge.IsTransient(err) || got != "" {
		t.Fatalf("Permission while Forgejo fails = %q, %v; want a transient failure", got, err)
	}
}
