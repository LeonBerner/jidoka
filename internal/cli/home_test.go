package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const homeCommit = "0123456789abcdef0123456789abcdef01234567"

// writeFiles writes each body to its path under root.
func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for path, body := range files {
		full := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// homeControl is a control directory with an agent, rules, the factory's core
// skill and a job's prompt, for a run of owner/repo whose home is acme/home,
// cloned with files. The environment says so.
func homeControl(t *testing.T, files map[string]string) (control, home string) {
	t.Helper()
	control = t.TempDir()
	writeFiles(t, control, map[string]string{
		"agents/implement.md":  "---\nharness: codex\n---\nChange the code.\n",
		"prompts/rules.md":     "Run headless.\n",
		"prompt.md":            "Add a currency field.",
		"skills/core/SKILL.md": "---\nname: core\ndescription: Read first.\n---\n",
	})
	home = runnerv1.ReadDirectory(control, "acme/home")
	if files != nil {
		writeFiles(t, home, files)
		if err := os.MkdirAll(filepath.Join(home, ".git"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("JIDOKA_REPO", "acme/storefront")
	t.Setenv("JIDOKA_BRANCH", "jidoka/7")
	t.Setenv("JIDOKA_BASE_BRANCH", "")
	for _, name := range []string{"JIDOKA_HARNESS", "JIDOKA_MODEL", "JIDOKA_EFFORT", "JIDOKA_ADVISOR", runnerv1.ReadReposEnv, runnerv1.UnreadableReposEnv} {
		t.Setenv(name, "")
	}
	t.Setenv(runnerv1.HomeRepoEnv, "acme/home")
	t.Setenv(runnerv1.HomeRepoDirEnv, home)
	t.Setenv(runnerv1.HomeRepoCommitEnv, homeCommit)
	return control, home
}

// A project's agent is told of its home first, after where it is working: which
// repository it is, where its clone is, to read its AGENTS.md first and that
// the project's own instructions win, that the clone is there to read before it
// decides, and the paths of the home's docs, without its skills, the AGENTS.md
// already named and hidden folders.
func TestAgentNamesTheHomeAndItsDocsAtTheTop(t *testing.T) {
	control, home := homeControl(t, map[string]string{
		"AGENTS.md":                        "Repositories are in ~/repos.\n",
		"README.md":                        "# Home\n",
		"docs/glossary.md":                 "# Glossary\n",
		"docs/adr/0001-money.md":           "# Money in cents\n",
		"docs/notes.txt":                   "not a doc\n",
		"skills/money/SKILL.md":            "---\nname: money\ndescription: Handle money.\n---\n",
		"skills/money/reference.md":        "# Not a doc of its own\n",
		".github/pull_request_template.md": "# Template\n",
		"node_modules/left/README.md":      "# A dependency\n",
	})

	system, _, _, err := agentTurn(control, "implement", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := "You are working in a clone of acme/storefront on branch jidoka/7.\nThe control directory is " + control + ". Files named below without a path are there.\n\n" +
		"This project's home repository is acme/home: it holds what the team's projects share. Its clone is at " + home + ", at commit " + homeCommit + " of its default branch, for you to read. You cannot change it.\n" +
		"Read " + filepath.Join(home, "AGENTS.md") + " before you start. Paths there, such as where the other repositories are kept, are for people's machines and not for this run. " +
		"Where they and this repository's own instructions disagree, follow this repository's: they are closer to the code.\n" +
		"The whole clone is there to read. Before you decide something the home may have settled, such as a name, a pattern or the form of an API, look there for a doc on it. " +
		"Where a doc in it is wrong or out of date, say so in assumptions.md: a job of this project cannot change the home.\n" +
		"Its docs, by their path in the clone:\n" +
		"- README.md\n- docs/adr/0001-money.md\n- docs/glossary.md\n\n" +
		"Run headless.\n\n" +
		"Skills you can read. Open a SKILL.md when its description fits the task:\n" +
		"- core: Read first. (" + filepath.Join(control, "skills", "core", "SKILL.md") + ")\n" +
		"- money: Handle money. (" + filepath.Join(home, "skills", "money", "SKILL.md") + ")\n\n" +
		"Change the code."
	if system != want {
		t.Fatalf("system =\n%s\nwant\n%s", system, want)
	}
}

// A home with more docs than the limit lists its top folders, each with how many
// docs it holds, and never the text of any.
func TestAgentListsTheFoldersOfAHomeWithManyDocs(t *testing.T) {
	files := map[string]string{"AGENTS.md": "Read the wiki.\n", "README.md": "# Home\n"}
	for index := range maxHomeDocs {
		files[fmt.Sprintf("wiki/page-%02d.md", index)] = "secret text of a page\n"
	}
	files["docs/glossary.md"] = "# Glossary\n"
	control, _ := homeControl(t, files)

	system, _, _, err := agentTurn(control, "implement", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("It has %d docs, too many to list. Search the clone for one. By folder:\n- the top folder (1)\n- docs/ (1)\n- wiki/ (%d)\n\n", maxHomeDocs+2, maxHomeDocs)
	if !strings.Contains(system, want) {
		t.Errorf("system =\n%s\nwant it to hold\n%s", system, want)
	}
	if strings.Contains(system, "page-00") || strings.Contains(system, "secret text") {
		t.Errorf("system lists pages past the limit:\n%s", system)
	}

	delete(files, "docs/glossary.md")
	delete(files, "wiki/page-00.md")
	control, _ = homeControl(t, files)
	system, _, _, err = agentTurn(control, "implement", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(system, "- README.md\n- wiki/page-01.md\n") || strings.Contains(system, "too many") {
		t.Errorf("a home with %d docs is not listed by path:\n%s", maxHomeDocs, system)
	}
}

// The home's skills join the index from skills/, .agents/skills/ and
// .claude/skills/, a folder two of them link to is listed once, the factory's
// skill wins over the home's of the same name, and a broken skill is left out
// with a warning, as is a second skill of one name, and the turn goes on.
func TestAgentAddsTheHomesSkillsAndTheFactorysWin(t *testing.T) {
	control, home := homeControl(t, map[string]string{
		"AGENTS.md":                        "Shared rules.\n",
		"skills/money/SKILL.md":            "---\nname: money\ndescription: Handle money.\n---\n",
		"skills/core/SKILL.md":             "---\nname: core\ndescription: The home's own router.\n---\n",
		".agents/skills/naming/SKILL.md":   "---\nname: naming\ndescription: Name things.\n---\n",
		".claude/skills/broken/SKILL.md":   "no front matter\n",
		".claude/skills/misnamed/SKILL.md": "---\nname: other\ndescription: Named for another folder.\n---\n",
		".claude/skills/naming/SKILL.md":   "---\nname: naming\ndescription: A second naming skill.\n---\n",
	})
	if err := os.MkdirAll(filepath.Join(home, ".claude", "skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "..", "skills", "money"), filepath.Join(home, ".claude", "skills", "money")); err != nil {
		t.Fatal(err)
	}

	var warnings bytes.Buffer
	system, _, _, err := agentTurn(control, "implement", &warnings)
	if err != nil {
		t.Fatal(err)
	}
	want := "Skills you can read. Open a SKILL.md when its description fits the task:\n" +
		"- core: Read first. (" + filepath.Join(control, "skills", "core", "SKILL.md") + ")\n" +
		"- money: Handle money. (" + filepath.Join(home, "skills", "money", "SKILL.md") + ")\n" +
		"- naming: Name things. (" + filepath.Join(home, ".agents", "skills", "naming", "SKILL.md") + ")\n\n"
	if !strings.Contains(system, want) {
		t.Errorf("system =\n%s\nwant it to hold\n%s", system, want)
	}
	for _, warning := range []string{
		"left out the home repository's skill in skills/core: the factory has a skill core, which wins",
		"left out the home repository's skill in .claude/skills/broken: SKILL.md: has no front matter",
		"left out the home repository's skill in .claude/skills/misnamed: SKILL.md names the skill \"other\", not its folder's",
		"left out the home repository's skill in .claude/skills/naming: the home has another skill naming, listed first",
	} {
		if !strings.Contains(warnings.String(), warning) {
			t.Errorf("warnings =\n%s\nwant %q", warnings.String(), warning)
		}
	}
	if strings.Contains(warnings.String(), "money") {
		t.Errorf("a skill linked from two folders was warned about:\n%s", warnings.String())
	}
}

// A project with no home gets the prompt it had before homes, and a home no step
// cloned is named, with what to do without it.
func TestAgentWithoutAHomeClone(t *testing.T) {
	control, home := homeControl(t, nil)
	t.Setenv(runnerv1.HomeRepoEnv, "")
	t.Setenv(runnerv1.HomeRepoDirEnv, "")
	t.Setenv(runnerv1.HomeRepoCommitEnv, "")
	system, _, _, err := agentTurn(control, "implement", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := "You are working in a clone of acme/storefront on branch jidoka/7.\nThe control directory is " + control + ". Files named below without a path are there.\n\n" +
		"Run headless.\n\n" +
		"Skills you can read. Open a SKILL.md when its description fits the task:\n" +
		"- core: Read first. (" + filepath.Join(control, "skills", "core", "SKILL.md") + ")\n\n" +
		"Change the code."
	if system != want {
		t.Fatalf("without a home, system =\n%s\nwant\n%s", system, want)
	}

	t.Setenv(runnerv1.HomeRepoEnv, "acme/home")
	t.Setenv(runnerv1.HomeRepoDirEnv, home)
	system, _, _, err = agentTurn(control, "implement", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if want := "This project's home repository is acme/home, which holds what the team's projects share, but no step cloned it to " + home + ", so you cannot read it."; !strings.Contains(system, want) {
		t.Errorf("system =\n%s\nwant it to hold %q", system, want)
	}
}

// The context jidoka agent records counts the home's AGENTS.md and a CLAUDE.md
// that is another file, beside the list of docs and the index in the system
// prompt. Docs the agent opens itself are not counted.
func TestAgentCountsTheHomesInstructionsInItsContext(t *testing.T) {
	control, home := homeControl(t, map[string]string{
		"AGENTS.md":        strings.Repeat("Shared rule.\n", 100),
		"CLAUDE.md":        strings.Repeat("Claude rule.\n", 20),
		"docs/glossary.md": strings.Repeat("A word.\n", 1000),
	})
	if got := homeInstructions(); len(got) != 2 || got[0] != filepath.Join(home, "AGENTS.md") || got[1] != filepath.Join(home, "CLAUDE.md") {
		t.Fatalf("instructions = %q", got)
	}
	system, _, _, err := agentTurn(control, "implement", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(system, "Read "+filepath.Join(home, "AGENTS.md")+" and "+filepath.Join(home, "CLAUDE.md")+" before you start.") {
		t.Errorf("system does not name both instruction files:\n%s", system)
	}
	if got, want := contextTokens(system, homeInstructions()), int64(len(system)+1300+260)/4; got != want {
		t.Errorf("context tokens = %d, want %d", got, want)
	}

	if err := os.Remove(filepath.Join(home, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("AGENTS.md", filepath.Join(home, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if got := homeInstructions(); len(got) != 1 {
		t.Errorf("a CLAUDE.md linked to AGENTS.md is named again: %q", got)
	}
}
