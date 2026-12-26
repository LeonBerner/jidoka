package cli

import (
	"regexp"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/fakegh"
)

func TestAPersonGetsFromStartToAJobWithWhatEachCommandSays(t *testing.T) {
	newMachine(t)
	fakegh.Install(t, "octo")
	server := startWith(t)
	defer server.wait(t)
	stops := regexp.MustCompile("[<,;.\"'`\n]")
	next := func(said, command string) []string {
		t.Helper()
		hints := hintedCommands(said, command)
		if len(hints) == 0 {
			t.Fatalf("want the next command %q in:\n%s", command, said)
		}
		return strings.Fields(strings.TrimPrefix(stops.Split(hints[0], 2)[0], "tsune "))
	}

	said := requireRefusedStart(t)
	add := next(said, "tsune project add")
	said = requireAnswer(t, runCommand(t, add...))
	requireSays(t, said, "tsune runner start")
	start := next(said, "tsune job start")
	said = requireAnswer(t, runCommand(t, append(start, "Fix the toast")...))
	show := next(said, "tsune job show")
	said = requireAnswer(t, runCommand(t, show...))
	requireSays(t, said, "Fix the toast", "owner/repo", "No runner is online")
}

func requireRefusedStart(t *testing.T) string {
	t.Helper()
	got := runCommand(t, "job", "start", "--repo", "owner/repo", "Fix the toast")
	requireTextError(t, got, 2)
	return got.stderr
}

func TestStartWithNoRepositoryNamesTheCommandThatConnectsOne(t *testing.T) {
	_, configPath := otherFolder(t)
	requireNextCommands(t, mustRun(t, "start", "--config", configPath), configPath, "tsune project add")
}

func TestTheStepsOfInitEndWithTheFirstJob(t *testing.T) {
	for name, test := range map[string]struct {
		args []string
		repo string
	}{"a repository": {[]string{"--repo", "acme/shop"}, "acme/shop"}, "no repository": {nil, "owner/name"}} {
		t.Run(name, func(t *testing.T) {
			newMachine(t)
			output := mustRun(t, append([]string{"init"}, test.args...)...)
			runner, job := strings.Index(output, "tsune runner start"), strings.Index(output, "tsune job start --repo "+test.repo)
			if runner < 0 || job < runner {
				t.Errorf("want the first job after the runner:\n%s", output)
			}
		})
	}
	_, configPath := otherFolder(t)
	directory := strings.TrimSuffix(configPath, "/config.yaml") + " new"
	requireNextCommands(t, mustRun(t, "init", directory), directory+"/config.yaml", "tsune job start")
}
