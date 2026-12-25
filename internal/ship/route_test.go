package ship

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func routeIn(t *testing.T, body string) string {
	t.Helper()
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, contract.RouteFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return directory
}

func unreadableRoute(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	if err := os.Mkdir(filepath.Join(directory, contract.RouteFile), 0o700); err != nil {
		t.Fatal(err)
	}
	return directory
}

func TestAddRouteEndsTheBodyWithTheRoute(t *testing.T) {
	const body = "## Summary\n\nThe export keeps its last row.\n\n\n"
	for _, test := range []struct {
		name, control, want string
	}{
		{name: "no control directory", control: "", want: body},
		{name: "no route.json", control: t.TempDir(), want: body},
		{
			name:    "a route",
			control: routeIn(t, `{"playbook":"bug-fix","reason":"The export dropped its last row.","principles":["fix-root-causes","show-the-check-fails"],"checks":["go test ./...","just lint"]}`),
			want: "## Summary\n\nThe export keeps its last row.\n\n" +
				"## Route\n\n" +
				"Followed the **Bug fix** playbook: The export dropped its last row.\n\n" +
				"- **Principles:** Fix root causes, Show the check fails\n" +
				"- **Checks:** `go test ./...`, `just lint`\n",
		},
		{
			name:    "a route without principles or checks",
			control: routeIn(t, `{"playbook":"investigation","reason":"A question, not a change.","principles":[]}`),
			want: "## Summary\n\nThe export keeps its last row.\n\n" +
				"## Route\n\n" +
				"Followed the **Investigation** playbook: A question, not a change.\n\n" +
				"- **Principles:** none\n" +
				"- **Checks:** none\n",
		},
		{
			name:    "an invalid route",
			control: routeIn(t, `{"playbook":"hotfix","reason":"r"}`),
			want: "## Summary\n\nThe export keeps its last row.\n\n" +
				"## Route\n\n" +
				"route.json is not valid, so this pull request cannot say which playbook ran: route.json has an unknown playbook \"hotfix\"\n",
		},
		{
			name:    "a route.json that cannot be read",
			control: unreadableRoute(t),
			want: "## Summary\n\nThe export keeps its last row.\n\n" +
				"## Route\n\n" +
				"route.json is not valid, so this pull request cannot say which playbook ran: route.json cannot be read: is a directory\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := AddRoute(body, test.control); got != test.want {
				t.Fatalf("AddRoute =\n%s\nwant\n%s", got, test.want)
			}
		})
	}
}

func TestAddRouteKeepsBackticksInACheck(t *testing.T) {
	control := routeIn(t, `{"playbook":"feature","reason":"r","checks":["echo `+"`date`"+`","a`+"``"+`b","`+"`"+`x"]}`)
	want := "- **Checks:** `` echo `date` ``, ```a``b```, `` `x ``\n"
	if got := AddRoute("Body", control); !strings.HasSuffix(got, want) {
		t.Fatalf("AddRoute =\n%s\nwant it to end with\n%s", got, want)
	}
}

func TestAddRouteKeepsTheNoteOnAnInvalidRouteShort(t *testing.T) {
	control := routeIn(t, `{"playbook":"`+strings.Repeat("x", 60<<10)+`","reason":"r"}`)
	added := strings.TrimPrefix(AddRoute("Body", control), "Body")
	if len(added) > 1000 || !strings.Contains(added, "route.json is not valid") {
		t.Fatalf("AddRoute added %d bytes: %.200q", len(added), added)
	}
}
