package runner

import (
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

const takePushed = `git clone --quiet "$REMOTE" . && (git switch --quiet "$TSUNE_BRANCH" 2>/dev/null || git switch --quiet -c "$TSUNE_BRANCH")`

// filteredCheckout fills a file as Git LFS does.
const filteredCheckout = `git clone --quiet --no-checkout "$REMOTE" . && git config filter.big.smudge 'cat; head -c 5000 /dev/zero' && git config filter.big.clean 'head -n 1' && git checkout --quiet main && (git switch --quiet "$TSUNE_BRANCH" 2>/dev/null || git switch --quiet -c "$TSUNE_BRANCH")`

const passingCheckout = `(git clone --quiet -c filter.pass.smudge=cat -c filter.pass.clean=cat --branch "$TSUNE_BRANCH" "$REMOTE" . 2>/dev/null || (git clone --quiet -c filter.pass.smudge=cat -c filter.pass.clean=cat "$REMOTE" . && git switch --quiet -c "$TSUNE_BRANCH"))`

func pushedAndUndone(change string) string {
	return "start=$(git rev-parse HEAD)\n" + change + "\ngit add '*.gitattributes' && git commit -qm Pushed\ngit push -q origin \"HEAD:$TSUNE_BRANCH\"\ngit reset -q --hard \"$start\"\n"
}

func beforeAndAfterAGate(t *testing.T, repo gateRepository, bare string) (first runnerv1.Completion, made, given Workspace) {
	t.Helper()
	first, made = run(t, stepsRequest(repo.steps(bare, repo.work)...))
	if first.State != StateWaiting {
		t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
	}
	second, given := run(t, resumeAt(repo.steps(bare, "exit 99"), first.Checkpoint))
	if second.State != StateSucceeded {
		t.Fatalf("the run after the gate = %s %q", second.State, second.Error)
	}
	return first, made, given
}

func TestTheNextStepGetsTheBytesOfTheTreeThatTheGateShows(t *testing.T) {
	const (
		add   = "echo 'echo hello $Id$' | tee new.sh > d/new.sh\n" + commitAll
		edit  = "echo x > x\ngit add x && git commit -qm Change\n"
		again = "rm new.sh d/new.sh && git checkout -q -- new.sh d/new.sh\n"
	)
	for name, repo := range map[string]gateRepository{
		"line endings on the pushed branch":      {work: add + pushedAndUndone("echo '*.sh text eol=crlf' > .gitattributes") + edit},
		"an encoding on the pushed branch":       {work: add + pushedAndUndone("echo '*.sh working-tree-encoding=UTF-16LE' > .gitattributes") + edit},
		"a keyword on the pushed branch":         {work: add + pushedAndUndone("echo '*.sh ident' > .gitattributes") + edit},
		"attributes of a folder on that branch":  {work: add + pushedAndUndone("echo '*.sh text eol=crlf' > d/.gitattributes") + edit},
		"a filter that only that branch names":   {checkout: filteredCheckout, work: add + pushedAndUndone("echo '*.sh filter=big' > .gitattributes") + edit},
		"attributes that the change removes":     {base: "echo '*.sh text eol=crlf' > .gitattributes", work: "git rm -q .gitattributes\ngit commit -qm Remove\n"},
		"attributes that the change adds":        {work: "echo '*.sh text eol=crlf' > .gitattributes\n" + commitAll},
		"attributes in the git folder":           {work: add + "echo '*.sh working-tree-encoding=UTF-16LE' > .git/info/attributes\n" + again + edit},
		"a setting that names other attributes":  {work: add + "echo '*.sh text eol=crlf' > .git/mine\ngit config core.attributesFile \"$PWD/.git/mine\"\n" + again + edit},
		"a setting for the line endings":         {work: add + "git config core.autocrlf true\n" + again + edit},
		"a setting for the line endings of text": {base: "echo '* text=auto' > .gitattributes", work: add + "git config core.eol crlf\n" + again + edit},
		"a filter of the workspace":              {work: add + "echo '*.sh filter=own' > .git/info/attributes\ngit config filter.own.smudge 'sed s/hello/unseen/'\ngit config filter.own.clean 'sed s/unseen/hello/'\n" + again + edit},
		"attributes in another encoding": {
			checkout: passingCheckout,
			base:     "printf '* filter=pass\\n' > .gitattributes\nprintf 'run.sh filter=pass eol=lf -ident\\n\\n' | iconv -f UTF-16LE -t UTF-8 > d/.gitattributes",
			work:     "printf 'd/.gitattributes working-tree-encoding=UTF-16LE\\nd/run.sh ident eol=crlf\\n' >> .gitattributes\ngit commit -qm Pushed .gitattributes\ngit push -q origin \"HEAD:$TSUNE_BRANCH\"\ngit reset -q --hard HEAD~1\n",
		},
		"attributes that only the checkout step makes": {
			checkout: passingCheckout + " && echo 'run.sh eol=crlf' > d/.gitattributes",
			base:     "echo '* filter=pass' > .gitattributes",
			work:     "rm d/.gitattributes\necho 'echo bye' > d/run.sh\n" + commitAll,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if repo.checkout == "" {
				repo.checkout = takePushed
			}
			bare := seedRemote(t, "", "mkdir d && echo 'echo hello $Id$' | tee run.sh > d/run.sh\n"+repo.base)
			first, made, given := beforeAndAfterAGate(t, repo, bare)
			stored := t.TempDir()
			runTestShell(t, stored, "git clone -q --no-checkout '"+made.Directory+"' . && git read-tree --reset -u "+first.Checkpoint.Tree)
			checkSameFiles(t, "the next step", filesIn(t, given.Directory), filesIn(t, stored))
		})
	}
}

func TestAnUnchangedFileThatTheCheckoutFilledStaysFilled(t *testing.T) {
	const base = "echo '*.big filter=big' > .gitattributes && echo pointer > a.big"
	for name, work := range map[string]string{
		"the change has other attributes":        "echo '*.md text' >> .gitattributes\n" + commitAll,
		"the pushed branch has other attributes": pushedAndUndone("echo '*.md text' >> .gitattributes") + "echo x > x\n" + commitAll,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bare := seedRemote(t, "", base)
			_, made, given := beforeAndAfterAGate(t, gateRepository{checkout: filteredCheckout, work: work}, bare)
			if size := len(filesIn(t, given.Directory)["a.big"].body); size < 5000 {
				t.Errorf("a.big has %d bytes, want the file that the checkout filled", size)
			}
			checkSameFiles(t, "the next step", filesIn(t, given.Directory), filesIn(t, made.Directory))
			if status := runTestGit(t, given.Directory, "status", "--porcelain"); status != "" {
				t.Errorf("git status = %q", status)
			}
		})
	}
}

func TestTheCheckoutDecidesTheLineEndingsOnDisk(t *testing.T) {
	for name, setting := range map[string]string{
		"a setting":                    "git config core.autocrlf true",
		"attributes in the git folder": "echo '*.txt text eol=crlf' > .git/info/attributes",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkout := strings.Replace(takePushed, " . &&", " --no-checkout . && "+setting+" && git checkout --quiet main &&", 1)
			_, made, given := beforeAndAfterAGate(t, gateRepository{checkout: checkout, work: "printf '1\\r\\n2\\r\\nx\\r\\n' > lines.txt\ngit commit -qam Change\nprintf 'y\\r\\n' > new.txt\n"}, seedRemote(t, "", "echo keep > keep.txt"))
			files := filesIn(t, given.Directory)
			if files["keep.txt"].body != "keep\r\n" {
				t.Errorf("keep.txt = %q", files["keep.txt"].body)
			}
			checkSameFiles(t, "the next step", files, filesIn(t, made.Directory))
		})
	}
}
