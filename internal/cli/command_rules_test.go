package cli

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

var exitNames = map[int][]string{
	0:   {},
	1:   {"failed"},
	2:   {"usage"},
	3:   {"not_found"},
	4:   {"refused"},
	5:   {"unreachable", "unavailable"},
	6:   {"not_allowed"},
	7:   {"revision"},
	130: {"interrupted"},
}

var stepCommands = []string{
	"agent", "agent-log", "check", "checkout", "gate", "holdout", "merge", "pr", "pr open", "push", "verdict", "verify",
}

const movesToTheAPI = "it opens the database today, and gets --json when it calls the API (#935)"

var withoutJSON = map[string]string{
	"admin export-events": "it always prints JSON lines",
	"forge credential":    "it speaks the format that git gives a credential helper",
	"forge token":         "it prints one secret for another program",
	"init":                "it writes files and prints the next steps for a person",
	"invite create":       movesToTheAPI,
	"invite list":         movesToTheAPI,
	"invite revoke":       movesToTheAPI,
	"kubernetes install":  "it changes a cluster and has no answer",
	"runner check":        "it prints the output of the step that it runs",
	"runner start":        "it runs until somebody stops it",
	"setup eject":         "it writes one file and has no answer",
	"start":               "it runs until somebody stops it",
	"token create":        movesToTheAPI,
	"token list":          movesToTheAPI,
	"token revoke":        movesToTheAPI,
	"update":              "it replaces the program and has no answer",
	"user disable":        movesToTheAPI,
	"user enable":         movesToTheAPI,
	"user list":           movesToTheAPI,
	"user set-role":       movesToTheAPI,
	"version":             "it prints one word",
}

func commandsOfAPerson() (runs, groups map[string]*cobra.Command) {
	runs, groups = map[string]*cobra.Command{}, map[string]*cobra.Command{}
	visibleCommands(rootForTests(), func(path string, command *cobra.Command) {
		switch {
		case slices.Contains(stepCommands, path):
		case command.HasSubCommands():
			groups[path] = command
		default:
			runs[path] = command
		}
	})
	return runs, groups
}

func TestEachCommandOfAPersonHasJSONOrAReason(t *testing.T) {
	commands, _ := commandsOfAPerson()
	cases := commandCases(t)
	for path, command := range commands {
		hasJSON := command.Flags().Lookup("json") != nil
		_, excused := withoutJSON[path]
		if hasJSON == excused {
			t.Errorf("tsune %s has --json = %v and a reason to have none = %v; want one of the two", path, hasJSON, excused)
		}
		if _, tried := cases[path]; hasJSON && !tried {
			t.Errorf("tsune %s has --json and no entry in commandCases, so no test checks its output and its errors", path)
		}
	}
	for _, path := range slices.Concat(slices.Sorted(maps.Keys(withoutJSON)), slices.Sorted(maps.Keys(cases))) {
		if commands[path] == nil {
			t.Errorf("a list of this test names tsune %s, which does not exist", path)
		}
	}
}

func TestNoCommandReplacesTheChecksOfTheRoot(t *testing.T) {
	var walk func(command *cobra.Command)
	walk = func(command *cobra.Command) {
		for _, child := range command.Commands() {
			if child.PersistentPreRun != nil || child.PersistentPreRunE != nil {
				t.Errorf("%s has a PersistentPreRun, so it loses the checks in root.go", child.CommandPath())
			}
			walk(child)
		}
	}
	walk(rootForTests())
}

func TestEachCommandThatCallsTheServerHasTheSameFlags(t *testing.T) {
	commands, _ := commandsOfAPerson()
	cases := commandCases(t)
	for path, command := range commands {
		flag := func(name string) string {
			if found := command.InheritedFlags().Lookup(name); found != nil {
				return found.Usage
			}
			if found := command.Flags().Lookup(name); found != nil {
				return found.Usage
			}
			return ""
		}
		if flag("url") == "" || strings.HasPrefix(path, "forge ") {
			continue
		}
		if token := flag("token"); !strings.Contains(token, "process list") || !strings.Contains(token, tokenEnv) {
			t.Errorf("the help of tsune %s --token is %q, want it to say that the process list shows the token, and to name %s", path, token, tokenEnv)
		}
		if cases[path].answers == nil {
			t.Errorf("tsune %s has --url and no answers in commandCases, so no test checks what it does with the errors of a server", path)
		}
	}
}

func TestAGroupRefusesACommandThatItDoesNotHave(t *testing.T) {
	_, groups := commandsOfAPerson()
	for path := range groups {
		got := runCommand(t, append(strings.Fields(path), "nosuch")...)
		requireTextError(t, got, 2)
		if !strings.Contains(got.stderr, "nosuch") {
			t.Errorf("tsune %s nosuch says %q, want the wrong name", path, got.stderr)
		}
	}
}

func TestAGroupIsVisibleOnlyWithACommandInIt(t *testing.T) {
	visibleCommands(rootForTests(), func(path string, command *cobra.Command) {
		if !command.Runnable() && !command.HasAvailableSubCommands() {
			t.Errorf("tsune %s is in the help and can do nothing", path)
		}
	})
}

func readCommandsPage(t *testing.T) string {
	t.Helper()
	page, err := os.ReadFile("../../docs/commands.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(page)
}

func tableRows(page string) [][]string {
	var rows [][]string
	for line := range strings.Lines(page) {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "|") {
			var cells []string
			for _, cell := range strings.Split(strings.Trim(line, "|"), "|") {
				cells = append(cells, strings.TrimSpace(cell))
			}
			rows = append(rows, cells)
		}
	}
	return rows
}

var inBackticks = regexp.MustCompile("`([^`]+)`")

func kindsInSource(t *testing.T) map[int][]string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[int][]string{0: {}}
	isKind := func(expression ast.Expr) bool {
		name, ok := expression.(*ast.Ident)
		return ok && name.Name == "failureKind"
	}
	read := func(literal *ast.CompositeLit) {
		if len(literal.Elts) != 2 {
			t.Fatalf("a failureKind has %d values, want a name and an exit code", len(literal.Elts))
		}
		var values [2]string
		for i, element := range literal.Elts {
			if named, ok := element.(*ast.KeyValueExpr); ok {
				element = named.Value
			}
			value, ok := element.(*ast.BasicLit)
			if !ok {
				t.Fatal("a failureKind has a value that is not a literal, so this test cannot compare it with docs/commands.md")
			}
			values[i] = value.Value
		}
		name, nameErr := strconv.Unquote(values[0])
		code, codeErr := strconv.Atoi(values[1])
		if err := errors.Join(nameErr, codeErr); err != nil {
			t.Fatal(err)
		}
		kinds[code] = append(kinds[code], name)
	}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		source, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(source, func(node ast.Node) bool {
			literal, ok := node.(*ast.CompositeLit)
			if !ok {
				return true
			}
			if isKind(literal.Type) {
				read(literal)
			}
			if list, ok := literal.Type.(*ast.ArrayType); ok && isKind(list.Elt) {
				for _, element := range literal.Elts {
					if kind, ok := element.(*ast.CompositeLit); ok && kind.Type == nil {
						read(kind)
					}
				}
			}
			return true
		})
	}
	return kinds
}

func TestTheCommandsPageHasEachKindOfFailure(t *testing.T) {
	if kinds := kindsInSource(t); !maps.EqualFunc(kinds, exitNames, slices.Equal) {
		t.Errorf("the code has the kinds %v, want %v. Add a new kind to exitNames and to docs/commands.md", kinds, exitNames)
	}
}

func TestTheCommandsPageHasEachExitCode(t *testing.T) {
	documented := map[int][]string{}
	for _, row := range tableRows(readCommandsPage(t)) {
		code, err := strconv.Atoi(strings.Trim(row[0], "`"))
		if err != nil {
			continue
		}
		if len(row) < 3 || row[2] == "" {
			t.Errorf("the row %q has no meaning, want | code | JSON code | meaning |", row)
			continue
		}
		if _, twice := documented[code]; twice {
			t.Errorf("docs/commands.md has the exit code %d twice", code)
		}
		documented[code] = []string{}
		for _, name := range inBackticks.FindAllStringSubmatch(row[1], -1) {
			documented[code] = append(documented[code], name[1])
		}
	}
	if !maps.EqualFunc(documented, exitNames, slices.Equal) {
		t.Errorf("docs/commands.md has the exit codes %v, want %v", documented, exitNames)
	}
}

func TestTheCommandsPageHasEachCommandOfAPerson(t *testing.T) {
	commands, _ := commandsOfAPerson()
	documented := map[string]string{}
	for _, row := range tableRows(readCommandsPage(t)) {
		text, isCommand := strings.CutPrefix(row[0], "`tsune ")
		if !isCommand {
			continue
		}
		root := rootForTests()
		found, _, err := root.Find(strings.Fields(strings.TrimSuffix(text, "`")))
		if err != nil || found == root {
			t.Errorf("docs/commands.md has %s, which is no command: %v", row[0], err)
			continue
		}
		path := strings.TrimPrefix(found.CommandPath(), "tsune ")
		if commands[path] == nil {
			t.Errorf("docs/commands.md has a row for tsune %s, which is not a command that a person runs", path)
		}
		documented[path] = row[len(row)-1]
	}
	for path, command := range commands {
		want := "No"
		if command.Flags().Lookup("json") != nil {
			want = "Yes"
		}
		if documented[path] != want {
			t.Errorf("the row of tsune %s in docs/commands.md ends with %q, want %q for --json", path, documented[path], want)
		}
	}
}

var flagInUsage = regexp.MustCompile(`(?m)^ +(--[a-z]+)`)

func TestTheCommandsPageHasEachFlagOfTheJobCommands(t *testing.T) {
	page := readCommandsPage(t)
	visibleCommands(rootForTests(), func(path string, command *cobra.Command) {
		if !strings.HasPrefix(path, "job ") {
			return
		}
		for _, flag := range flagInUsage.FindAllStringSubmatch(command.Flags().FlagUsages(), -1) {
			if !strings.Contains(page, "`"+flag[1]) {
				t.Errorf("docs/commands.md does not have the flag %s of tsune %s", flag[1], path)
			}
		}
	})
}
