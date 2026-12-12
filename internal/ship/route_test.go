package ship

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/skills"
)

// routeIn is a control directory whose route.json holds body.
func routeIn(t *testing.T, body string) string {
	t.Helper()
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, RouteFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return directory
}

// unreadableRoute is a control directory whose route.json is a directory. The
// error says so without saying where the control directory is.
func unreadableRoute(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	if err := os.Mkdir(filepath.Join(directory, RouteFile), 0o700); err != nil {
		t.Fatal(err)
	}
	return directory
}

// jsonList is a JSON array of n copies of item.
func jsonList(item string, n int) string {
	return "[" + strings.TrimSuffix(strings.Repeat(item+",", n), ",") + "]"
}

func TestReadRouteTakesOnlyAWellFormedRoute(t *testing.T) {
	for _, test := range []struct {
		name, body string
		want       Route
		// wantErr is part of the error that says what is wrong, or "" for a
		// valid route.
		wantErr string
	}{
		{
			name: "full",
			body: `{"playbook":"bug-fix","reason":"  The export\n  dropped   its last row. ","principles":["fix-root-causes","show-the-check-fails"],"checks":["go test   ./...","just\tlint"]}`,
			want: Route{Playbook: "bug-fix", Reason: "The export dropped its last row.", Principles: []Principle{"fix-root-causes", "show-the-check-fails"}, Checks: []string{"go test ./...", "just lint"}},
		},
		{
			name: "minimal",
			body: `{"playbook":"investigation","reason":"A question, not a change."}`,
			want: Route{Playbook: "investigation", Reason: "A question, not a change."},
		},
		{
			name: "at every limit",
			body: `{"playbook":"feature","reason":"` + strings.Repeat("é", 300) + `","checks":` + jsonList(`"`+strings.Repeat("é", 200)+`"`, 20) + `}`,
			want: Route{Playbook: "feature", Reason: strings.Repeat("é", 300), Checks: slices.Repeat([]string{strings.Repeat("é", 200)}, 20)},
		},
		{name: "not JSON", body: `playbook: bug-fix`, wantErr: "route.json is not valid JSON"},
		{name: "unknown field", body: `{"playbook":"bug-fix","reason":"r","confidence":"high"}`, wantErr: `unknown field "confidence"`},
		{name: "two objects", body: `{"playbook":"bug-fix","reason":"r"} {"playbook":"feature","reason":"r"}`, wantErr: "route.json must hold one JSON object"},
		{name: "no playbook", body: `{"reason":"r"}`, wantErr: "route.json has no playbook"},
		{name: "unknown playbook", body: `{"playbook":"hotfix","reason":"r"}`, wantErr: `route.json has an unknown playbook "hotfix"`},
		{name: "unknown principle", body: `{"playbook":"bug-fix","reason":"r","principles":["move-fast"]}`, wantErr: `route.json has an unknown principle "move-fast"`},
		{name: "duplicate principle", body: `{"playbook":"bug-fix","reason":"r","principles":["fix-root-causes","prove-it-works","fix-root-causes"]}`, wantErr: `route.json names the principle "fix-root-causes" twice`},
		{name: "no reason", body: `{"playbook":"bug-fix","reason":" \n\t "}`, wantErr: "route.json has no reason"},
		{name: "reason too long", body: `{"playbook":"bug-fix","reason":"` + strings.Repeat("é", 301) + `"}`, wantErr: "route.json reason is longer than 300 characters"},
		{name: "too many checks", body: `{"playbook":"bug-fix","reason":"r","checks":` + jsonList(`"go test ./..."`, 21) + `}`, wantErr: "route.json has more than 20 checks"},
		{name: "empty check", body: `{"playbook":"bug-fix","reason":"r","checks":["go test ./...","  "]}`, wantErr: "route.json check 2 is empty"},
		{name: "check too long", body: `{"playbook":"bug-fix","reason":"r","checks":["` + strings.Repeat("é", 201) + `"]}`, wantErr: "route.json check 1 is longer than 200 characters"},
		{name: "file too big", body: `{"playbook":"bug-fix","reason":"r"}` + strings.Repeat(" ", 64<<10), wantErr: "route.json is larger than 64 KiB"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := ReadRoute(routeIn(t, test.body))
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("ReadRoute = %+v, %v, want an error that says %q", got, err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Playbook != test.want.Playbook || got.Reason != test.want.Reason || !slices.Equal(got.Principles, test.want.Principles) || !slices.Equal(got.Checks, test.want.Checks) {
				t.Fatalf("ReadRoute = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestReadRouteWithoutAFileIsErrNoRoute(t *testing.T) {
	if _, err := ReadRoute(t.TempDir()); !errors.Is(err, ErrNoRoute) {
		t.Fatalf("ReadRoute = %v, want ErrNoRoute", err)
	}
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

// A check is a code span that CommonMark reads back as the check: its fence is
// one backtick longer than the longest run inside it, with a space inside the
// fence when the check starts or ends with a backtick.
func TestAddRouteKeepsBackticksInACheck(t *testing.T) {
	control := routeIn(t, `{"playbook":"feature","reason":"r","checks":["echo `+"`date`"+`","a`+"``"+`b","`+"`"+`x"]}`)
	want := "- **Checks:** `` echo `date` ``, ```a``b```, `` `x ``\n"
	if got := AddRoute("Body", control); !strings.HasSuffix(got, want) {
		t.Fatalf("AddRoute =\n%s\nwant it to end with\n%s", got, want)
	}
}

// An invalid route.json can be up to 64 KiB of anything. What the pull request
// says about it stays short, so the forge still takes the body.
func TestAddRouteKeepsTheNoteOnAnInvalidRouteShort(t *testing.T) {
	control := routeIn(t, `{"playbook":"`+strings.Repeat("x", 60<<10)+`","reason":"r"}`)
	added := strings.TrimPrefix(AddRoute("Body", control), "Body")
	if len(added) > 1000 || !strings.Contains(added, "route.json is not valid") {
		t.Fatalf("AddRoute added %d bytes: %.200q", len(added), added)
	}
}

// A run reports its route with the titles a person reads, or why route.json
// is not valid in a few hundred characters, and never the screens.
func TestReportRouteGivesTheRouteWithItsTitlesOrWhyItIsNotValid(t *testing.T) {
	body := `{"playbook":"bug-fix","reason":" The handler  returned 500. ","principles":["fix-root-causes","show-the-check-fails"],` +
		`"checks":["go test ./..."],"screens":[{"name":"Toast","light":"toast-light.png","dark":"toast-dark.png"}]}`
	got := ReportRoute([]byte(body))
	want := runnerv1.Route{
		Playbook:      "bug-fix",
		PlaybookTitle: "Bug fix",
		Reason:        "The handler returned 500.",
		Principles:    []runnerv1.RoutePrinciple{{Name: "fix-root-causes", Title: "Fix root causes"}, {Name: "show-the-check-fails", Title: "Show the check fails"}},
		Checks:        []string{"go test ./..."},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReportRoute = %+v, want %+v", got, want)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("a route ReportRoute gives fails Validate: %v", err)
	}

	invalid := ReportRoute([]byte(`{"playbook":"` + strings.Repeat("x", 60<<10) + `","reason":"r"}`))
	if invalid.Playbook != "" || !strings.HasPrefix(invalid.Invalid, "route.json has an unknown playbook") || utf8.RuneCountInString(invalid.Invalid) > maxRouteNoteRunes+1 {
		t.Fatalf("ReportRoute of an unknown playbook = %.200q", invalid.Invalid)
	}
	if err := invalid.Validate(); err != nil {
		t.Fatalf("an invalid route ReportRoute gives fails Validate: %v", err)
	}
	if empty := ReportRoute(nil); empty.Invalid == "" {
		t.Fatalf("ReportRoute of an empty route.json = %+v, want why it is not valid", empty)
	}
}

// TestRouteNamesMatchTheCoreSkill holds the names a route may use to the core
// skill's files, so adding, renaming or retitling a playbook or principle
// there changes what route.json takes in the same change.
func TestRouteNamesMatchTheCoreSkill(t *testing.T) {
	matchSkillFiles(t, "core/playbooks", playbooks)
	matchSkillFiles(t, "core/references/principles", principles)
}

// matchSkillFiles reports each name in names with no file in folder of the
// skills, each file there that names does not hold, and each title that is
// not the file's first-line heading.
func matchSkillFiles[Name ~string](t *testing.T, folder string, names map[Name]string) {
	t.Helper()
	entries, err := fs.ReadDir(skills.Files, folder)
	if err != nil {
		t.Fatal(err)
	}
	files := map[Name]bool{}
	for _, entry := range entries {
		base, ok := strings.CutSuffix(entry.Name(), ".md")
		if entry.IsDir() || !ok {
			continue
		}
		name := Name(base)
		files[name] = true
		content, err := fs.ReadFile(skills.Files, folder+"/"+entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		heading, _, _ := strings.Cut(string(content), "\n")
		title, wanted := names[name]
		switch {
		case !wanted:
			t.Errorf("%s/%s has no title in route.go, so route.json cannot name it", folder, entry.Name())
		case heading != "# "+title:
			t.Errorf("%s/%s starts with %q, but route.go titles it %q", folder, entry.Name(), heading, title)
		}
	}
	for name := range names {
		if !files[name] {
			t.Errorf("route.json may name %q, which has no file in skills/%s", name, folder)
		}
	}
}
