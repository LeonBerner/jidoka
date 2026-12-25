package runner

import (
	"net"
	"reflect"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/egress"
)

var githubHosts = []string{"github.com", "api.github.com", "codeload.github.com", "uploads.github.com"}

func TestATokenGoesOnlyToTheHostsOfItsForge(t *testing.T) {
	for name, test := range map[string]struct {
		repository, kind, api string
		want                  []string
		plain                 bool
	}{
		"GitHub":                        {repository: "acme/shop", want: githubHosts},
		"GitHub by its host":            {repository: "github.com/acme/shop", kind: "github", want: githubHosts},
		"Forgejo":                       {repository: "git.example.test/acme/shop", kind: "forgejo", want: []string{"git.example.test"}},
		"Forgejo with an API root":      {repository: "git.example.test/acme/shop", kind: "forgejo", api: "https://API.example.test/api/v1", want: []string{"git.example.test", "api.example.test:443"}},
		"an API root with a port":       {repository: "git.example.test:8443/acme/shop", kind: "forgejo", api: "https://git.example.test:3000/api/v1", want: []string{"git.example.test:8443", "git.example.test:3000"}},
		"an API root over plain HTTP":   {repository: "git.example.test/acme/shop", kind: "forgejo", api: "http://git.example.test/api/v1", want: []string{"git.example.test", "http://git.example.test:80"}, plain: true},
		"plain HTTP on a port":          {repository: "git.example.test/acme/shop", kind: "forgejo", api: "http://git.example.test:3000/api/v1", want: []string{"git.example.test", "http://git.example.test:3000"}, plain: true},
		"no repository, so no token":    {},
		"an API root that is no URL":    {repository: "git.example.test/acme/shop", kind: "forgejo", api: "git.example.test"},
		"a repository that has no name": {repository: "https://"},
	} {
		t.Run(name, func(t *testing.T) {
			broken := test.want == nil && test.repository != ""
			token, read, plain, err := TokenHosts(runnerv1.RunRequest{Repository: test.repository, ForgeKind: test.kind, ForgeAPIURL: test.api})
			if !reflect.DeepEqual(token, test.want) || read != nil || plain != test.plain || (err != nil) != broken {
				t.Errorf("the token goes to %q, reads %q, plain %v, err = %v; want %q", token, read, plain, err, test.want)
			}
			if test.repository == "" {
				return
			}
			token, read, plain, err = TokenHosts(runnerv1.RunRequest{Read: []runnerv1.ReadRepository{
				{Repository: "acme/home"}, {Repository: test.repository, ForgeKind: test.kind, ForgeAPIURL: test.api},
			}})
			want := [][]string{githubHosts, test.want}
			if broken {
				want = nil
			}
			if token != nil || !reflect.DeepEqual(read, want) || plain != test.plain || (err != nil) != broken {
				t.Errorf("the token to read goes to %q, the token %q, plain %v, err = %v; want %q", read, token, plain, err, want)
			}
		})
	}
}

func TestTheCredentialsOfARunNameTheirHostsAndNoOther(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MODEL_KEY", "model-key")
	credentials, err := ServeCredentials([]config.Credential{{Name: "MODEL_KEY", Hosts: []string{"api.example.test"}}}, egress.Options{}, listener, listener.Addr().String(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(credentials.Close)
	opened, err := credentials.Open(runnerv1.RunRequest{
		Repository: "git.example.test/acme/shop", ForgeKind: "forgejo", ForgeAPIURL: "https://git.example.test:3000/api/v1",
		Read: []runnerv1.ReadRepository{{Repository: "acme/home"}, {Repository: "code.example.test/acme/docs", ForgeKind: "forgejo"}},
	}, Tokens{Forge: "run", Agent: "agent", Read: []string{"home", "docs"}})
	if err != nil {
		t.Fatal(err)
	}
	forge := []string{"git.example.test", "git.example.test:3000"}
	type bound struct {
		name, placeholder string
		hosts             []string
	}
	want := []bound{
		{"MODEL_KEY", opened.Environment[0][len("MODEL_KEY="):], []string{"api.example.test"}},
		{"the forge token", opened.Token, forge},
		{"the agents' forge token", opened.Agent, forge},
		{"the token to read acme/home", opened.Read[0], githubHosts},
		{"the token to read code.example.test/acme/docs", opened.Read[1], []string{"code.example.test"}},
	}
	// The proxy shows nobody which hosts a run may reach with a credential, so
	// this test looks into it.
	held := reflect.ValueOf(opened.run).Elem().FieldByName("credentials")
	var got []bound
	for index := range held.Len() {
		each := held.Index(index)
		var hosts []string
		for host := range each.FieldByName("Hosts").Len() {
			hosts = append(hosts, each.FieldByName("Hosts").Index(host).String())
		}
		got = append(got, bound{each.FieldByName("Name").String(), each.FieldByName("Placeholder").String(), hosts})
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the proxy binds %+v\nwant %+v", got, want)
	}
}
