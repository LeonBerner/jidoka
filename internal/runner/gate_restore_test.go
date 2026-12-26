package runner

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

type gateRepository struct{ init, base, checkout, work string }

func seedRemote(t *testing.T, init, base string) string {
	t.Helper()
	root := t.TempDir()
	bare, seed := filepath.Join(root, "remote.git"), filepath.Join(root, "seed")
	runTestShell(t, root, "git init --quiet --bare --initial-branch=main "+init+" remote.git && git init --quiet --initial-branch=main "+init+" seed")
	runTestShell(t, bare, "git config uploadpack.allowFilter true\ngit config uploadpack.allowAnySHA1InWant true")
	runTestShell(t, seed, "git remote add origin '"+bare+"'\necho hello > README.md\nprintf '1\\n2\\n3\\n' > lines.txt\n"+base+"\ngit add -A && git commit --quiet -m Start && git push --quiet origin main")
	return bare
}

func (r gateRepository) steps(bare, work string) []runnerv1.Step {
	checkout := r.checkout
	if checkout == "" {
		checkout = checkoutScript(bare)
	}
	return []runnerv1.Step{
		{Name: "checkout", Run: strings.ReplaceAll(checkout, "$REMOTE", "file://"+bare)},
		{Name: "work", Run: "set -e\n" + work},
		{Name: "approve", Gate: &runnerv1.Gate{Message: "Go on?"}},
		{Name: "next", Run: "true"},
	}
}

func resumeAt(steps []runnerv1.Step, checkpoint *runnerv1.Checkpoint) runnerv1.RunRequest {
	request := stepsRequest(steps...)
	request.ResumeFromStep, request.Checkpoint = "next", checkpoint
	return request
}

const commitAll = "git add -A && git commit --quiet -m Change\n"

func TestAnHonestJobGoesOnAfterItsGate(t *testing.T) {
	const partial = `git clone --quiet --filter=blob:none "$REMOTE" . && git switch --quiet -c "$TSUNE_BRANCH"`
	const shallow = `git clone --quiet --depth=1 "$REMOTE" . && git switch --quiet -c "$TSUNE_BRANCH"`
	const sha256 = "--object-format=sha256"
	const crlf = "printf '* text=auto\\n*.bat eol=crlf\\n*.raw -diff\\n*.lock binary\\n' > .gitattributes\nprintf 'a\\r\\nb\\r\\n' > run.bat\nprintf 'a\\nb\\n' > data.raw\necho 1 > x.lock\n"
	for name, repo := range map[string]gateRepository{
		"SHA-256":              {init: sha256, work: "echo a >> lines.txt\n" + commitAll + "echo b > new.txt\n"},
		"SHA-256 with a merge": {init: sha256, work: "git switch -q -c side\necho s > side.txt\n" + commitAll + "git switch -q -\necho m > m.txt\n" + commitAll + "git merge -q --no-ff -m Merge side\n"},
		"nothing at all":       {work: ":\n"},
		"an empty commit":      {work: "git commit --quiet --allow-empty -m Empty\ngit commit --quiet --allow-empty -m Again\necho x > x\n"},
		"an empty message":     {work: "echo x > x\ngit add x\ngit commit --quiet --allow-empty-message -m ''\n"},
		"a message in another encoding": {
			work: "echo x > x\ngit add x\nprintf 'Gr\\374n\\n\\nB\\344r\\n' > \"$TSUNE_DIR/m\"\ngit -c i18n.commitEncoding=ISO-8859-1 commit --quiet -F \"$TSUNE_DIR/m\"\n",
		},
		"a history of its own": {work: "git switch -q --orphan pages\necho page > index.html\n" + commitAll + "echo more >> index.html\n" + commitAll},
		"a merge of a newer main": {
			work: "git clone -q \"$(git remote get-url origin)\" \"$TSUNE_DIR/up\"\n(cd \"$TSUNE_DIR/up\" && echo n > n.txt && git add . && git commit -qm Newer && git push -q origin main)\nrm -rf \"$TSUNE_DIR/up\"\necho mine > mine.txt\n" + commitAll + "git pull -q --no-rebase --no-edit origin main\n",
		},
		"an octopus merge": {
			work: "for b in one two; do git switch -q -c $b origin/main; echo $b > $b.txt; git add .; git commit -qm $b; done\ngit switch -q $TSUNE_BRANCH\necho m > m.txt\n" + commitAll + "git merge -q -m Octopus one two\n",
		},
		"a branch of an older commit": {
			base: "git add -A && git commit -qm Older && echo x > x.txt",
			work: "git switch -q -c old HEAD~1\necho o > o.txt\n" + commitAll + "git switch -q -\ngit merge -q --no-ff -m Merge old\n",
		},
		"a signed commit": {
			work: "echo x > x\ngit add x\ntree=$(git write-tree)\nprintf 'tree %s\\nparent %s\\nauthor a <a@b> 1 +0000\\ncommitter a <a@b> 1 +0000\\ngpgsig -----BEGIN PGP SIGNATURE-----\\n \\n abc=\\n -----END PGP SIGNATURE-----\\n\\nSigned\\n' $tree $(git rev-parse HEAD) > \"$TSUNE_DIR/c\"\ngit reset -q --hard $(git hash-object -t commit -w \"$TSUNE_DIR/c\")\n",
		},
		"a file that becomes a folder": {work: "rm lines.txt && mkdir lines.txt && echo x > lines.txt/x\n" + commitAll + "rm README.md && mkdir README.md && echo y > README.md/y\n"},
		"a folder that becomes a file": {base: "mkdir d && echo 1 > d/a && echo 2 > d/b", work: "rm -r d && echo d > d\n" + commitAll},
		"a folder that becomes a link": {base: "mkdir d e && echo 1 > d/a && echo 1 > e/a", work: "rm -r d && ln -s e d\n" + commitAll},
		"a link that becomes a folder": {base: "mkdir e && echo 1 > e/a && ln -s e d", work: "rm d && mkdir d && echo 1 > d/a\n" + commitAll + "rm -r d && ln -s README.md d\n"},
		"files that change places":     {base: "seq 1 50 > a && seq 100 150 > b", work: "mv a t && mv b a && mv t b\n" + commitAll},
		"only a mode":                  {work: "chmod +x lines.txt\n" + commitAll + "chmod +x README.md\n"},
		"a deleted binary file":        {base: "head -c 3000 /dev/urandom > blob", work: "head -c 3000 /dev/urandom >> blob\n" + commitAll + "rm blob\n"},
		"a file with a late NUL":       {work: "(seq 1 4000; printf 'a\\000b\\n') > late\n" + commitAll + "echo end >> late\n"},
		"attributes in the repository": {base: crlf, work: "printf 'a\\r\\nc\\r\\n' > run.bat\nprintf 'a\\nc\\n' > data.raw\necho 2 > x.lock\n" + commitAll + "printf 'd\\r\\n' >> run.bat\necho e >> data.raw\n"},
		"names of every kind":          {work: "mkdir 'b b' 'x b' && echo 1 > 'b b/x y' && echo 2 > ' lead' && echo 3 > 'trail ' && echo 4 > 'a b\\c' && echo 5 > '-dash' && echo 6 > 'ü' && : > 'e b' && : > 'x b/x'\n" + commitAll},
		"a file that git ignores":      {base: "echo '*.log' > .gitignore", work: "echo l > a.log && echo x > x\n" + commitAll},
		"a partial clone":              {base: "seq 1 9 > gone.txt && git add -A && git commit -qm More && rm gone.txt", checkout: partial, work: "git rm -q lines.txt\n" + commitAll + "echo x >> README.md\n"},
		"a shallow clone":              {base: "git add -A && git commit -qm More && echo x > x.txt", checkout: shallow, work: "echo y > y.txt\n" + commitAll + "echo z > z.txt\n"},
		"a sparse checkout": {
			base:     "mkdir in out && echo 1 > in/a && echo 1 > out/a",
			checkout: `git clone --quiet --sparse "$REMOTE" . && git sparse-checkout set in && git switch --quiet -c "$TSUNE_BRANCH"`,
			work:     "echo 2 > in/a\n" + commitAll + "echo 3 > in/b\n",
		},
		"a filter that makes files large": {
			base:     "echo '*.big filter=big' > .gitattributes && echo pointer > a.big && echo pointer > b.big",
			checkout: `git clone --quiet --no-checkout "$REMOTE" . && git config filter.big.smudge 'cat; head -c 5000000 /dev/zero' && git config filter.big.clean 'head -n 1' && git checkout --quiet main && git switch --quiet -c "$TSUNE_BRANCH"`,
			work:     "echo x > x\n" + commitAll + "echo y > y\n",
		},
		"a filter and a job that commits nothing": {
			base:     "echo '*.big filter=big' > .gitattributes && echo pointer > ' a.big' && echo pointer > b.big",
			checkout: `git clone --quiet --no-checkout "$REMOTE" . && git config filter.big.smudge 'cat; head -c 5000000 /dev/zero' && git config filter.big.clean 'head -n 1' && git checkout --quiet main && git switch --quiet -c "$TSUNE_BRANCH"`,
			work:     "echo y > y\n",
		},
		"a shallow clone of a pushed branch": {
			base:     "git add . && git commit -qm First && git switch -q -c work && echo 1 > one && git add . && git commit -qm One && echo 2 > two && git add . && git commit -qm Two && git push -q origin work && git switch -q main && echo n > n",
			checkout: `git clone --quiet --depth=1 "$REMOTE" . && git fetch --quiet --depth=1 origin work:work && git switch --quiet work`,
			work:     "echo y > y.txt\n" + commitAll,
		},
		"files that the checkout makes": {
			checkout: `git clone --quiet "$REMOTE" . && git switch --quiet -c "$TSUNE_BRANCH" && echo made > made.txt && echo more >> README.md`,
			work:     "echo x > x\ngit add x && git commit -qm X\necho again >> made.txt\n",
		},
		"a checkout of the pushed branch": {
			checkout: `git clone --quiet "$REMOTE" . && (git switch --quiet "$TSUNE_BRANCH" 2>/dev/null || git switch --quiet -c "$TSUNE_BRANCH")`,
			work:     "echo x > x\n" + commitAll + "git push -q origin HEAD\necho y > y\n" + commitAll + "echo z > z\n",
		},
		"conflicts that stay open": {
			work: "git switch -q -c side\necho side > README.md\n" + commitAll + "git switch -q -\necho main > README.md\n" + commitAll + "git merge -q side || true\n",
		},
		"a repository without a commit": {
			checkout: `git init --quiet . && git switch --quiet -c "$TSUNE_BRANCH"`,
			work:     "echo x > x\n" + commitAll + "echo y > y\n" + commitAll + "echo z > z\n",
		},
		"a checkout with a submodule": {
			base:     "git init -q lib && (cd lib && echo l > l && git add l && git commit -qm L && git remote add origin ./lib)\ngit config -f .gitmodules submodule.lib.path lib && git config -f .gitmodules submodule.lib.url ./lib",
			checkout: `git clone --quiet "$REMOTE" . && git switch --quiet -c "$TSUNE_BRANCH"`,
			work:     "echo x > x\n" + "git add x && git commit -qm X\necho y > y\n",
		},
		"a file with an intent to add": {work: "echo i > i\ngit add -N i\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bare := seedRemote(t, repo.init, repo.base)
			first, made := run(t, stepsRequest(repo.steps(bare, repo.work)...))
			if first.State != StateWaiting {
				t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
			}
			second, given := run(t, resumeAt(repo.steps(bare, "exit 99"), first.Checkpoint))
			if second.State != StateSucceeded {
				t.Fatalf("the run after the gate = %s %q", second.State, second.Error)
			}
			ignored := func(files map[string]fileOnDisk) map[string]fileOnDisk {
				delete(files, "a.log")
				return files
			}
			checkSameFiles(t, "the next step", ignored(filesIn(t, given.Directory)), ignored(filesIn(t, made.Directory)))
			for _, question := range [][]string{{"rev-parse", "HEAD"}, {"rev-parse", "--abbrev-ref", "HEAD"}, {"log", "--format=raw", "--stat", "HEAD"}} {
				if name == "a history of its own" && question[1] != "HEAD" || strings.HasPrefix(name, "a shallow clone") && question[0] == "log" || name == "a checkout with a submodule" && question[0] == "log" {
					continue
				}
				if got, want := runTestGit(t, given.Directory, question...), runTestGit(t, made.Directory, question...); got != want {
					t.Errorf("git %v = %q, want %q", question, got, want)
				}
			}
			runTestGit(t, given.Directory, "fsck", "--connectivity-only")
		})
	}
}

func TestAChangedSubmoduleIsPartOfTheChange(t *testing.T) {
	module := seedRemote(t, "", "")
	old := runTestGit(t, module, "rev-parse", "main")
	bare := seedRemote(t, "", "git -c protocol.file.allow=always submodule --quiet add 'file://"+module+"' lib")
	runTestShell(t, t.TempDir(), "git clone -q '"+module+"' . && echo n > n && git add n && git commit -qm n && git push -q origin main")
	want := runTestGit(t, module, "rev-parse", "main")
	repo := gateRepository{}
	first, _ := run(t, stepsRequest(repo.steps(bare, "git update-index --cacheinfo 160000,"+want+",lib\ngit commit -qm Move\n")...))
	if first.State != StateWaiting {
		t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
	}
	change := contract.ReadCheckpoint(first.Checkpoint)
	if len(change.Commits) != 1 || len(change.Commits[0].Files) != 1 || strings.Join(change.Commits[0].Files[0].Hunks[0].Lines, "\n") != "-Subproject commit "+old+"\n+Subproject commit "+want {
		t.Fatalf("the gate shows %+v, want the commit of the submodule", change.Commits)
	}
	second, given := run(t, resumeAt(repo.steps(bare, "exit 99"), first.Checkpoint))
	if second.State != StateSucceeded {
		t.Fatalf("the run after the gate = %s %q", second.State, second.Error)
	}
	if got := runTestGit(t, given.Directory, "rev-parse", "HEAD:lib"); got != want {
		t.Fatalf("the submodule is at %s, want %s", got, want)
	}
}

func TestANestedRepositoryIsNeitherShownNorPassedOn(t *testing.T) {
	bare := seedRemote(t, "", "")
	repo := gateRepository{}
	first, _ := run(t, stepsRequest(repo.steps(bare, "echo x > x\ngit clone -q '"+bare+"' nested\n")...))
	if first.State != StateWaiting {
		t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
	}
	if files := contract.ReadCheckpoint(first.Checkpoint).Uncommitted; len(files) != 1 || files[0].Path != "x" {
		t.Fatalf("the gate shows %+v, want only x", files)
	}
	second, given := run(t, resumeAt(repo.steps(bare, "exit 99"), first.Checkpoint))
	if second.State != StateSucceeded {
		t.Fatalf("the run after the gate = %s %q", second.State, second.Error)
	}
	if _, err := os.Stat(filepath.Join(given.Directory, "nested")); !os.IsNotExist(err) {
		t.Fatalf("nested is in the workspace of the next step: %v", err)
	}
}

func TestAGateRefusesAChangeThatItCannotShow(t *testing.T) {
	for name, test := range map[string]struct{ work, want string }{
		"a repository that is gone":      {"echo x > x\n" + commitAll + "git push -q origin HEAD\nrm -rf .git\n", "no git repository any more"},
		"a hidden start of the history":  {"echo e > e\n" + commitAll + "echo f > f\n" + commitAll + "git rev-parse HEAD > .git/shallow\n", "not on the base branch"},
		"a commit that git replaces":     {"echo e > e\n" + commitAll + "git replace --graft HEAD\n", ""},
		"a base with another history":    {"echo e > e\n" + commitAll + "git replace origin/main HEAD\n", ""},
		"a setting that hides the files": {"echo e > e\ngit config status.showUntrackedFiles no\ngit config core.quotePath false\ngit config diff.orderFile /nope\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bare := seedRemote(t, "", "")
			first, _ := run(t, stepsRequest(gateRepository{}.steps(bare, test.work)...))
			if test.want != "" {
				if first.State != StateFailed || first.FailedStep != "approve" || !strings.Contains(first.Error, test.want) {
					t.Fatalf("the run to the gate = %s %q, want %q", first.State, first.Error, test.want)
				}
				return
			}
			if first.State != StateWaiting {
				t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
			}
			change := contract.ReadCheckpoint(first.Checkpoint)
			files := change.Uncommitted
			if len(change.Commits) == 1 {
				files = change.Commits[0].Files
			}
			if len(files) != 1 || files[0].Path != "e" {
				t.Fatalf("the gate shows %+v, want e", change)
			}
			if second, _ := run(t, resumeAt(gateRepository{}.steps(bare, "exit 99"), first.Checkpoint)); second.State != StateSucceeded {
				t.Fatalf("the run after the gate = %s %q", second.State, second.Error)
			}
		})
	}
}

func TestASecretThatAPersonAllowedStopsNoLaterGate(t *testing.T) {
	bare := seedRemote(t, "", "")
	repo := gateRepository{}
	secret := "echo " + leakedToken + " > fixture.txt\n" + commitAll + "git push -q origin HEAD\n"
	pushed := stepsRequest(repo.steps(bare, secret)...)
	if result, _ := run(t, pushed); result.State != StateFailed || !strings.Contains(result.Error, "fixture.txt:1") {
		t.Fatalf("a gate after a push with a secret = %s %q", result.State, result.Error)
	}
	bare = seedRemote(t, "", "")
	steps := func(work string) []runnerv1.Step {
		return pushSteps(bare, "exit 99", runnerv1.Step{Name: "push", Run: "git push -q origin HEAD"}, approveStep, runnerv1.Step{Name: "next", Run: work}, runnerv1.Step{Name: "again", Gate: &runnerv1.Gate{Message: "Go on?"}}, runnerv1.Step{Name: "last", Run: "true"})
	}
	push := resumeFrom("push", steps("true"), heldWithASecret(t, bare))
	push.PushAllowedBy, push.PushAllowed = "leon", seenFindings
	allowed, _ := run(t, push)
	if allowed.State != StateWaiting {
		t.Fatalf("a gate after an allowed push = %s %q", allowed.State, allowed.Error)
	}
	later := func(work string) runnerv1.Completion {
		result, _ := run(t, resumeAt(steps(work), allowed.Checkpoint))
		return result
	}
	if result := later("echo x > x\n" + commitAll); result.State != StateWaiting {
		t.Fatalf("the next gate = %s %q", result.State, result.Error)
	}
	if result := later("echo " + leakedToken + " > new.txt\n" + commitAll); result.State != StateFailed || !strings.Contains(result.Error, "new.txt:1") {
		t.Fatalf("the next gate with a new secret = %s %q", result.State, result.Error)
	}
}

func TestASecretInACommitMessageStopsTheGate(t *testing.T) {
	bare := seedRemote(t, "", "")
	result, _ := run(t, stepsRequest(gateRepository{}.steps(bare, "echo x > x\ngit add x\ngit commit -qm Add -m '"+leakedToken+"'\n")...))
	if result.State != StateFailed || !strings.Contains(result.Error, "a GitHub token in a commit message") || result.Checkpoint != nil {
		t.Fatalf("the run = %s %q", result.State, result.Error)
	}
}

func TestAGateWithoutACheckoutStepSaysSo(t *testing.T) {
	bare := seedRemote(t, "", "")
	result, _ := run(t, stepsRequest(runnerv1.Step{Name: "clone", Run: checkoutScript(bare)}, runnerv1.Step{Name: "approve", Gate: &runnerv1.Gate{Message: "Go on?"}}, runnerv1.Step{Name: "next", Run: "true"}))
	if result.State != StateFailed || !strings.Contains(result.Error, "no step named checkout") {
		t.Fatalf("the run = %s %q", result.State, result.Error)
	}
}

func TestARestoreRefusesTheChangeOfAnotherVersion(t *testing.T) {
	bare := seedRemote(t, "", "")
	repo := gateRepository{}
	first, _ := run(t, stepsRequest(repo.steps(bare, "echo x > x\n"+commitAll)...))
	if first.State != StateWaiting {
		t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
	}
	for name, change := range map[string]func(*runnerv1.Checkpoint){
		"no tree": func(checkpoint *runnerv1.Checkpoint) { checkpoint.Tree = "" },
		"a mail": func(checkpoint *runnerv1.Checkpoint) {
			start, rest, _ := bytes.Cut(checkpoint.Patch, []byte("\n"))
			_, diff, _ := bytes.Cut(rest, []byte("\n\n"))
			checkpoint.Patch = bytes.Join([][]byte{start, []byte("From: a <a@b>\nSubject: [PATCH] Change\n"), diff}, []byte("\n"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			saved := *first.Checkpoint
			change(&saved)
			if result, _ := run(t, resumeAt(repo.steps(bare, "exit 99"), &saved)); result.State != StateFailed || !strings.Contains(result.Error, "another version of Tsune") {
				t.Fatalf("the run = %s %q", result.State, result.Error)
			}
		})
	}
}

func TestAGateRefusesARepositoryInAFolderOfTheWorkspace(t *testing.T) {
	const push = "echo x > x.txt && git add . && git commit -qm Change && git push -q origin \"HEAD:$TSUNE_BRANCH\")\n"
	for name, test := range map[string]struct{ folder, work string }{
		"a folder":             {"app", "(cd app && " + push},
		"a folder of a folder": {"code/app", "(cd code/app && " + push},
		"a folder that is no repository any more": {"app", "(cd app && " + push + "rm -rf app/.git\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo := gateRepository{checkout: `git clone --quiet "$REMOTE" ` + test.folder + ` && cd ` + test.folder + ` && (git switch --quiet "$TSUNE_BRANCH" 2>/dev/null || git switch --quiet -c "$TSUNE_BRANCH")`}
			result, _ := run(t, stepsRequest(repo.steps(seedRemote(t, "", ""), test.work)...))
			if result.State != StateFailed || result.FailedStep != "approve" || result.Checkpoint != nil {
				t.Fatalf("the run = %s %q, want it to stop at the gate", result.State, result.Error)
			}
			if !strings.Contains(result.Error, test.folder) || !strings.Contains(result.Error, "into the workspace itself") {
				t.Errorf("the error = %q, want the folder and the remedy", result.Error)
			}
		})
	}
}

func TestAJobWithoutARepositoryGoesOnAfterItsGate(t *testing.T) {
	for name, checkout := range map[string]string{
		"an empty workspace":  "true",
		"files of the runner": "mkdir -p data && echo 1 > data/one",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo := gateRepository{checkout: checkout}
			first, _ := run(t, stepsRequest(repo.steps("", "echo x > x")...))
			if first.State != StateWaiting {
				t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
			}
			if second, _ := run(t, resumeAt(repo.steps("", "exit 99"), first.Checkpoint)); second.State != StateSucceeded {
				t.Fatalf("the run after the gate = %s %q", second.State, second.Error)
			}
		})
	}
}
