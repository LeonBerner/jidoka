package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const notInEffect = "tsune: the files are not in effect until you fix this\n"

func TestSetupNeverSaysThatFilesAreInEffectWhenTheFactoryDoesNotLoad(t *testing.T) {
	const theirRules = "Our rules.\n"
	for _, test := range []struct{ name, path, body, problem string }{
		{"a prompt in another case", "prompts/Rules.md", theirRules, "prompts/Rules.md and prompts/rules.md differ only in case"},
		{"an overlay in another case", "projects/owner/app/prompts/Rules.md", theirRules, "projects/owner/app/prompts/Rules.md and prompts/rules.md differ only in case"},
		{"another extension", "prompts/rules.markdown", theirRules, "prompts/rules.markdown: nothing reads this name"},
		{"a wrong agent", "agents/review.md", brokenAgent, "agents/review.md: must start with ---"},
		{"a wrong pipeline", "pipelines/careful.yaml", "description: [not closed\n", "pipelines/careful.yaml: "},
		{"a pipeline that extends nothing", "pipelines/careful.yaml", "extends: gone\n", `careful: extends unknown pipeline "gone"`},
		{"a wrong skill", "skills/core/SKILL.md", "---\nname: core\n---\n", "skill core: SKILL.md: "},
		{"a wrong price list", "prices.yaml", "[not closed\n", "prices.yaml: "},
		{"an automation for a repository that config.yaml does not list", "automations/daily.md", "---\nschedule: \"0 9 * * *\"\ntimezone: UTC\nrepo: owner/app\npipeline: default\n---\nLook.\n", `automation daily: repository "owner/app" is not connected`},
		{"a default pipeline that config.yaml misspells", "config.yaml", "server:\n  default_pipeline: ghost\n\ngithub:\n  handle: tsune-bot\n", `default_pipeline "ghost" is not in the factory`},
	} {
		t.Run(test.name, func(t *testing.T) {
			folder := folderWith(t, map[string]string{"agents/implement.md": ourAgent})
			target := "factory/" + test.path
			if test.path == "config.yaml" {
				target = test.path
			}
			writeConfigFile(t, filepath.Dir(folder), target, test.body)
			requireRefusal(t, 1, []string{"check"}, test.problem)
			_, _, checked := setup(t, "check")
			for _, args := range [][]string{{"show"}, {"diff"}, {"show", "agents/implement.md"}, {"diff", "agents/implement.md"}, {"show", "scripts/check.sh"}, {"diff", "scripts/check.sh"}} {
				var both bytes.Buffer
				exitCode := Execute(t.Context(), append([]string{"setup"}, args...), strings.NewReader(""), &both, &both, "test")
				if exitCode != 1 || !strings.HasPrefix(both.String(), checked) || !strings.HasSuffix(both.String(), notInEffect) {
					t.Errorf("setup %q exits %d and prints\n%s\nwant exit 1, the problems of setup check first, and %q last", args, exitCode, both.String(), notInEffect)
				}
				if strings.Contains(both.String(), "files in effect") || strings.Contains(both.String(), "file in effect") {
					t.Errorf("setup %q says that files are in effect:\n%s", args, both.String())
				}
			}
			requireSameProblemsAsJSON(t)
		})
	}
}

func requireSameProblemsAsJSON(t *testing.T) {
	t.Helper()
	problemsOf := func(command string) []string {
		exitCode, stdout, _ := setup(t, command, "--json")
		var answer struct{ Problems []string }
		if err := json.Unmarshal([]byte(stdout), &answer); err != nil || exitCode != 1 || len(answer.Problems) == 0 {
			t.Errorf("setup %s --json exits %d (%v) and prints %q; want exit 1 and the problems", command, exitCode, err, stdout)
		}
		return answer.Problems
	}
	checked := problemsOf("check")
	for _, command := range []string{"show", "diff"} {
		if got := problemsOf(command); !slices.Equal(got, checked) {
			t.Errorf("setup %s --json has the problems %q, and setup check has %q", command, got, checked)
		}
	}
}

func TestSetupStillPrintsTheFilesOfAFactoryThatDoesNotLoad(t *testing.T) {
	folder := folderWith(t, map[string]string{
		"agents/implement.md": ourAgent,
		"agents/review.md":    brokenAgent,
		"prompts/rules.md":    builtIn(t, "prompts/rules.md"),
	})
	const problems = "tsune: the factory does not load:\nagents/review.md: must start with --- YAML front matter that names its harness\n" + notInEffect
	list := listing(t, map[string]string{
		"agents/implement.md": "folder (changed)",
		"agents/review.md":    "folder (changed)",
		"prompts/rules.md":    "folder (equal)",
	}, "%d files, and none is in effect until you fix the problem. The folder is %s.\n", folder)
	diffs := diffOf(t, "agents/implement.md", ourAgent) + diffOf(t, "agents/review.md", brokenAgent)
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"show"}, list},
		{[]string{"show", "agents/review.md"}, brokenAgent},
		{[]string{"show", "scripts/check.sh"}, builtIn(t, "scripts/check.sh")},
		{[]string{"diff"}, diffs + "\nEqual to the built-in files. Delete these copies to get updates:\n  prompts/rules.md\n"},
		{[]string{"diff", "agents/review.md"}, diffOf(t, "agents/review.md", brokenAgent)},
	} {
		if exitCode, stdout, stderr := setup(t, test.args...); exitCode != 1 || stdout != test.want || stderr != problems {
			t.Errorf("setup %q exits %d, stdout =\n%s\nstderr = %q\nwant exit 1, stdout\n%s\nand stderr %q", test.args, exitCode, stdout, stderr, test.want, problems)
		}
	}

	exitCode, stdout, _ := setup(t, "show", "agents/review.md", "--json")
	if exitCode != 1 {
		t.Errorf("setup show --json exits %d, want 1", exitCode)
	}
	requireJSON(t, stdout, object{
		"folder":   folder,
		"problems": []string{"agents/review.md: must start with --- YAML front matter that names its harness"},
		"files":    []object{{"path": "agents/review.md", "origin": "folder", "change": "changed", "content": brokenAgent}},
	})
}

func TestSetupNeverShowsABuiltInFileForOneInAnotherCase(t *testing.T) {
	folderWith(t, map[string]string{"prompts/Rules.md": "Our rules.\n"})
	for _, command := range []string{"show", "diff"} {
		requireRefusal(t, 1, []string{command, "prompts/rules.md"}, "prompts/Rules.md and prompts/rules.md differ only in case")
		if _, stdout, _ := setup(t, command); strings.Contains(stdout, "prompts/rules.md") {
			t.Errorf("setup %s names the built-in file:\n%s", command, stdout)
		}
	}
}

func TestSetupWithAnEmptyDirDoesNotReadTheConfiguredFolder(t *testing.T) {
	folderWith(t, nil)
	for _, args := range [][]string{{"show"}, {"diff"}, {"check"}, {"eject", "prompts/rules.md"}} {
		requireRefusal(t, 2, append(args, "--dir", ""), "--dir", "does not exist")
	}
}

func TestSetupWithDirNeedsNoConfigExceptToCheck(t *testing.T) {
	directory := inTempDirectory(t)
	writeConfigFile(t, directory, "ours/prompts/rules.md", "Our rules.\n")
	requireSetup(t, "show", "--dir", "ours")
	requireSetup(t, "diff", "--dir", "ours")
	requireSetup(t, "eject", "agents/review.md", "--dir", "ours")
	requireRefusal(t, 2, []string{"check", "--dir", "ours"}, "no config.yaml")
	writeConfigFile(t, directory, "ours/agents/review.md", brokenAgent)
	for _, command := range []string{"show", "diff"} {
		if exitCode, stdout, stderr := setup(t, command, "--dir", "ours"); exitCode != 1 || stdout == "" || !strings.Contains(stderr, "agents/review.md: must start with ---") {
			t.Errorf("setup %s exits %d, stdout = %q, stderr = %q; want the problem and the files", command, exitCode, stdout, stderr)
		}
	}
}

func TestSetupWithDirReadsTheFolderAgainstAConfigThatIsThere(t *testing.T) {
	directory, _ := configured(t)
	writeConfigFile(t, directory, "config.yaml", "server:\n  default_pipeline: ours\n\ngithub:\n  handle: tsune-bot\n")
	writeConfigFile(t, directory, "candidate/pipelines/ours.yaml", ourPipeline)
	writeConfigFile(t, directory, "other/prompts/rules.md", "Our rules.\n")
	for _, command := range []string{"show", "diff", "check"} {
		requireSetup(t, command, "--dir", "candidate")
		if exitCode, _, stderr := setup(t, command, "--dir", "other"); exitCode != 1 || !strings.Contains(stderr, `default_pipeline "ours" is not in the factory`) {
			t.Errorf("setup %s --dir other exits %d, stderr = %q; want the default pipeline that it does not have", command, exitCode, stderr)
		}
	}
}

func TestSetupExitsWith1WhenTheFolderIsAFile(t *testing.T) {
	_, folder := configured(t)
	if err := os.WriteFile(folder, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"show"}, {"diff"}, {"check"}, {"eject", "prompts/rules.md"}} {
		requireRefusal(t, 1, args, filepath.Base(folder))
	}
}

func TestSetupWithDirRefusesAConfigThatIsWrongOrNamedAndMissing(t *testing.T) {
	directory := inTempDirectory(t)
	writeConfigFile(t, directory, "ours/prompts/rules.md", "Our rules.\n")
	writeConfigFile(t, directory, "wrong.yaml", "colour: red\n")
	for _, args := range [][]string{{"show"}, {"diff"}, {"check"}, {"eject", "agents/review.md"}} {
		requireRefusal(t, 2, append(args, "--dir", "ours", "--config", "wrong.yaml"), "colour")
		requireRefusal(t, 2, append(args, "--dir", "ours", "--config", "gone.yaml"), "gone.yaml")
	}
	writeConfigFile(t, directory, "config.yaml", "colour: red\n")
	for _, args := range [][]string{{"show"}, {"diff"}, {"check"}, {"eject", "agents/review.md"}} {
		requireRefusal(t, 2, append(args, "--dir", "ours"), "colour")
	}
}

func TestSetupWithDirAndNoConfigHasNoProblemWithARepository(t *testing.T) {
	directory := inTempDirectory(t)
	writeConfigFile(t, directory, "ours/automations/daily.md", "---\nschedule: \"0 9 * * *\"\ntimezone: UTC\nrepo: owner/app\npipeline: default\n---\nLook.\n")
	requireSetup(t, "show", "--dir", "ours")
}

func TestSetupAsJSONNamesTheProblemOfAFileThatItCannotRead(t *testing.T) {
	folder := folderWith(t, map[string]string{"prompts/Rules.md": "Our rules.\n"})
	want := object{
		"folder":   folder,
		"problems": []string{"prompts/Rules.md and prompts/rules.md differ only in case: rename or remove one of them"},
		"files":    []object{},
	}
	for _, command := range []string{"show", "diff"} {
		exitCode, stdout, _ := setup(t, command, "prompts/rules.md", "--json")
		if exitCode != 1 {
			t.Errorf("setup %s --json exits %d, want 1", command, exitCode)
		}
		requireJSON(t, stdout, want)
	}
}

func TestSetupShowAndDiffFindEachProblemThatOnlyALoadFinds(t *testing.T) {
	big := strings.Repeat("x", 1<<20-1)
	for _, test := range []struct {
		name, problem string
		files         map[string]string
	}{
		{"a wrong manifest", "manifest: ", map[string]string{"manifest.yaml": "[not closed\n"}},
		{"too much only together with the built-in files", "less than 4 MiB", map[string]string{"prompts/a.md": big, "prompts/b.md": big, "prompts/c.md": big, "prompts/d.md": big}},
	} {
		t.Run(test.name, func(t *testing.T) {
			folderWith(t, test.files)
			requireRefusal(t, 1, []string{"check"}, test.problem)
			for _, command := range []string{"show", "diff"} {
				if exitCode, _, stderr := setup(t, command); exitCode != 1 || !strings.Contains(stderr, test.problem) || !strings.HasSuffix(stderr, notInEffect) {
					t.Errorf("setup %s exits %d, stderr = %q; want %q", command, exitCode, stderr, test.problem)
				}
			}
		})
	}
}

func TestSetupDiffListsProjectOverlaysApart(t *testing.T) {
	const overlay = "projects/owner/app/prompts/rules.md"
	folderWith(t, map[string]string{"agents/security.md": ourAgent, overlay: "Rules of one project.\n"})
	want := "New files, with no built-in file:\n  agents/security.md\n\nProject overlays, which change the shared files for one project:\n  " + overlay + "\n"
	if got := requireSetup(t, "diff"); got != want {
		t.Errorf("setup diff prints %q, want %q", got, want)
	}
	if got, want := requireSetup(t, "diff", overlay), overlay+" is a project overlay, which changes the shared files for one project.\n"; got != want {
		t.Errorf("setup diff of an overlay prints %q, want %q", got, want)
	}
}

func TestSetupAsJSONHasTheAbsolutePathOfTheFolder(t *testing.T) {
	directory, _ := configured(t)
	writeConfigFile(t, directory, "ours/prompts/rules.md", "Our rules.\n")
	for _, command := range []string{"show", "diff", "check"} {
		var answer struct{ Folder string }
		if err := json.Unmarshal([]byte(requireSetup(t, command, "--dir", "ours", "--json")), &answer); err != nil || !filepath.IsAbs(answer.Folder) || filepath.Base(answer.Folder) != "ours" {
			t.Errorf("setup %s has the folder %q (%v), want an absolute path", command, answer.Folder, err)
		}
	}
}

func TestSetupDiffOfABuiltInFileAsJSON(t *testing.T) {
	folder := folderWith(t, nil)
	requireJSON(t, requireSetup(t, "diff", "agents/review.md", "--json"), object{
		"folder": folder, "problems": []string{}, "files": []object{{"path": "agents/review.md", "origin": "program"}},
	})
}

func TestSetupCheckOfWhatInitWrites(t *testing.T) {
	folder := filepath.Join(initFactory(t), "factory")
	exitCode, stdout, stderr := setup(t, "check")
	if exitCode != 0 || !strings.HasPrefix(stdout, allLoaded) || strings.Count(stdout, "\n") != 2 || !strings.Contains(stdout, folder+": replaces ") {
		t.Errorf("setup check exits %d, stdout = %q", exitCode, stdout)
	}
	want := "tsune: warning: these files equal the built-in ones. Delete them to get updates:\n"
	for _, path := range builtInPaths(t) {
		want += "  " + path + "\n"
	}
	if stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

func TestSetupNeverLetsTheTextOfAFileForgeALine(t *testing.T) {
	const forged = "factory loads: 9 pipelines"
	folderWith(t, map[string]string{"agents/review.md": "---\nharness: claude\n\"x\\n" + forged + "\": red\n---\nReview.\n"})
	for _, command := range []string{"check", "show"} {
		_, _, stderr := setup(t, command)
		if !strings.Contains(stderr, forged) || strings.Contains(stderr, "\n"+forged) {
			t.Errorf("setup %s prints %q, want the text of the file not at the start of a line", command, stderr)
		}
	}
}
