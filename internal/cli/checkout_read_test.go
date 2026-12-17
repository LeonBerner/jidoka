package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// projects gives a run in a home repository a control directory and the named
// projects to read, each a remote with two commits on main that git reaches by
// the project's own URL, as a step reaches the forge through its credential
// helper. A name in unreachable has no remote.
func projects(t *testing.T, names []string, unreachable ...string) (control string, tips map[string]string) {
	t.Helper()
	root := t.TempDir()
	control, tips = t.TempDir(), map[string]string{}
	source := filepath.Join(root, "source")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	runGitCLI(t, root, "init", "--quiet", "--initial-branch=main", source)
	runGitCLI(t, source, "commit", "--quiet", "--allow-empty", "-m", "first")
	runGitCLI(t, source, "commit", "--quiet", "--allow-empty", "-m", "second")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv("GIT_CONFIG_COUNT", "0")
	for index, name := range append(append([]string{}, names...), unreachable...) {
		remote := filepath.Join(root, name+".git")
		if index < len(names) {
			runGitCLI(t, root, "init", "--quiet", "--bare", "--initial-branch=main", remote)
			runGitCLI(t, source, "push", "--quiet", remote, "main")
			tips[name] = runGitCLI(t, remote, "rev-parse", "main")
		}
		t.Setenv(fmt.Sprintf("GIT_CONFIG_KEY_%d", index), "url."+remote+".insteadOf")
		t.Setenv(fmt.Sprintf("GIT_CONFIG_VALUE_%d", index), "https://github.com/"+name+".git")
	}
	t.Setenv("GIT_CONFIG_COUNT", fmt.Sprint(len(names)+len(unreachable)))
	t.Setenv("JIDOKA_DIR", control)
	t.Setenv(runnerv1.ReadReposEnv, strings.Join(append(append([]string{}, names...), unreachable...), " "))
	t.Setenv(runnerv1.UnreadableReposEnv, "")
	t.Chdir(t.TempDir())
	return control, tips
}

func readCheckout(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	code = Execute(t.Context(), append([]string{"checkout", "--read"}, args...), strings.NewReader(""), &out, &errs, "test")
	return code, out.String(), errs.String()
}

// A planning job clones every project of its home before its agent starts: each
// at the tip of its default branch without history, with its path printed.
// Nothing of the job's own repository is cloned.
func TestCheckoutReadAllClonesEveryProjectAtItsTip(t *testing.T) {
	control, tips := projects(t, []string{"acme/payments", "acme/storefront"})
	code, stdout, stderr := readCheckout(t, "--all")
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
	payments, storefront := runnerv1.ReadDirectory(control, "acme/payments"), runnerv1.ReadDirectory(control, "acme/storefront")
	if stdout != payments+"\n"+storefront+"\n" {
		t.Fatalf("printed %q, want the two paths", stdout)
	}
	for name, directory := range map[string]string{"acme/payments": payments, "acme/storefront": storefront} {
		if head := runGitCLI(t, directory, "rev-parse", "HEAD"); head != tips[name] {
			t.Errorf("%s is at %s, want the tip %s", name, head, tips[name])
		}
		if count := runGitCLI(t, directory, "rev-list", "--count", "--all", "HEAD"); count != "1" {
			t.Errorf("the clone of %s has %s commits, want 1", name, count)
		}
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
		t.Fatalf("the workspace holds %v, %v; want nothing", entries, err)
	}
}

// One project that cannot be cloned does not stop the others. The step says
// which is missing and goes on, and the agent is told, with the projects that
// were left out of the run, so its plan can say what it could not see. Once the
// project can be cloned, by name, the agent hears no more of it.
func TestCheckoutReadAllGoesOnWithoutAProjectItCannotClone(t *testing.T) {
	control, _ := projects(t, []string{"acme/payments"}, "acme/storefront")
	t.Setenv(runnerv1.UnreadableReposEnv, "acme/secret")
	code, stdout, stderr := readCheckout(t, "--all")
	payments := runnerv1.ReadDirectory(control, "acme/payments")
	if code != 0 || stdout != payments+"\n" {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "could not clone acme/storefront") || !strings.Contains(stderr, "cloned 1 of 2 repositories. Missing: acme/storefront") {
		t.Fatalf("stderr = %q, want the missing project", stderr)
	}
	if _, err := os.Stat(runnerv1.ReadDirectory(control, "acme/storefront")); !os.IsNotExist(err) {
		t.Fatalf("a failed clone left something: %v", err)
	}
	told := readReposPrompt(control)
	for _, want := range []string{
		"- acme/payments: " + payments,
		"Could not be cloned. `jidoka checkout --read <repository>` tries again:\n- acme/storefront: git fetch:",
		"Left out, because whoever the job acts for may not read them or Jidoka could not reach them: acme/secret.",
		"say which it is",
	} {
		if !strings.Contains(told, want) {
			t.Errorf("the agent is told\n%s\nwant %q", told, want)
		}
	}

	projects(t, []string{"acme/storefront"})
	t.Setenv("JIDOKA_DIR", control)
	if code, _, stderr := readCheckout(t, "acme/storefront"); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
	if told := readReposPrompt(control); strings.Contains(told, "Could not be cloned") || !strings.Contains(told, "- acme/storefront: "+runnerv1.ReadDirectory(control, "acme/storefront")) {
		t.Fatalf("the agent is told\n%s", told)
	}
}

func TestCheckoutReadAllFailsWhenNoProjectCouldBeCloned(t *testing.T) {
	projects(t, nil, "acme/payments", "acme/storefront")
	if code, stdout, stderr := readCheckout(t, "--all"); code == 0 || stdout != "" || !strings.Contains(stderr, "could not clone acme/payments, acme/storefront") {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
}

// A very large home would fill the runner's disk, so --all refuses more projects
// than --max and says to clone by name. Nothing is cloned.
func TestCheckoutReadAllRefusesAHomeOverTheLimit(t *testing.T) {
	control, _ := projects(t, []string{"acme/a", "acme/b", "acme/c"})
	code, _, stderr := readCheckout(t, "--all", "--max", "2")
	if code == 0 || !strings.Contains(stderr, "may read 3 repositories, more than --max 2") || !strings.Contains(stderr, "jidoka checkout --read <repository>") {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
	if entries, err := os.ReadDir(control); err != nil || len(entries) != 0 {
		t.Fatalf("the control directory holds %v, %v; want nothing", entries, err)
	}
	if code, _, stderr := readCheckout(t, "--all", "--max", "3"); code != 0 {
		t.Fatalf("with --max 3: code = %d, stderr = %q", code, stderr)
	}
	many := make([]string, defaultMaxReadClones+1)
	for index := range many {
		many[index] = fmt.Sprintf("acme/p%d", index)
	}
	t.Setenv(runnerv1.ReadReposEnv, strings.Join(many, " "))
	if code, _, stderr := readCheckout(t, "--all"); code == 0 || !strings.Contains(stderr, "more than --max 50") {
		t.Fatalf("without --max: code = %d, stderr = %q", code, stderr)
	}
}

// By name, a step gets one project and its path. It is not cloned twice, a
// repository that is not a project of the home is refused with the names of
// those that are, and one that was left out is refused with why.
func TestCheckoutReadClonesAProjectByNameAndRefusesAnyOther(t *testing.T) {
	control, _ := projects(t, []string{"acme/payments", "acme/storefront"})
	t.Setenv(runnerv1.UnreadableReposEnv, "acme/secret")
	storefront := runnerv1.ReadDirectory(control, "acme/storefront")
	code, stdout, stderr := readCheckout(t, "Acme/Storefront")
	if code != 0 || stdout != storefront+"\n" {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
	if _, err := os.Stat(runnerv1.ReadDirectory(control, "acme/payments")); !os.IsNotExist(err) {
		t.Fatalf("a project nobody named was cloned: %v", err)
	}
	if told := readReposPrompt(control); !strings.Contains(told, "Not cloned: acme/payments. `jidoka checkout --read <repository>` clones one and prints its path.") {
		t.Fatalf("the agent is told\n%s", told)
	}

	// No remote is reachable now, and the clone that is there is enough.
	t.Setenv("GIT_CONFIG_COUNT", "0")
	if code, stdout, stderr := readCheckout(t, "acme/storefront"); code != 0 || stdout != storefront+"\n" {
		t.Fatalf("again: code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}

	for name, want := range map[string]string{
		"acme/other":  "acme/other is not a repository this run may read. It may read: acme/payments, acme/storefront",
		"acme/secret": "acme/secret was left out of what this run may read",
	} {
		if code, stdout, stderr := readCheckout(t, name); code == 0 || stdout != "" || !strings.Contains(stderr, want) {
			t.Errorf("%s: code = %d, stdout = %q, stderr = %q; want %q", name, code, stdout, stderr, want)
		}
	}
	t.Setenv(runnerv1.ReadReposEnv, "")
	if code, _, stderr := readCheckout(t, "acme/storefront"); code == 0 || !strings.Contains(stderr, "only a run in a home repository reads the projects that name it") {
		t.Fatalf("outside a home: code = %d, stderr = %q", code, stderr)
	}
}

func TestCheckoutTakesRepositoriesOnlyWithRead(t *testing.T) {
	projects(t, []string{"acme/payments"})
	for _, args := range [][]string{{"checkout", "acme/payments"}, {"checkout", "--all"}, {"checkout", "--read"}, {"checkout", "--read", "--all", "acme/payments"}, {"checkout", "--read", "--all", "--max", "0"}} {
		var stdout, stderr bytes.Buffer
		if code := Execute(t.Context(), args, strings.NewReader(""), &stdout, &stderr, "test"); code == 0 || stdout.Len() != 0 {
			t.Errorf("%v: code = %d, stdout = %q", args, code, stdout.String())
		}
	}
}

// An agent in a repository that is nobody's home hears nothing of projects.
func TestAnAgentOutsideAHomeIsToldOfNoProjects(t *testing.T) {
	t.Setenv(runnerv1.ReadReposEnv, "")
	t.Setenv(runnerv1.UnreadableReposEnv, "")
	if told := readReposPrompt(t.TempDir()); told != "" {
		t.Fatalf("the agent is told %q", told)
	}
}
