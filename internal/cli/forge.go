package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgejo"
	githubforge "github.com/LeonBerner/jidoka/internal/forge/github"
	"github.com/LeonBerner/jidoka/internal/forgeauth"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/spf13/cobra"
)

func stepForge(command string) (forge.Step, forge.RepoRef, error) {
	text := os.Getenv("JIDOKA_REPO")
	if text == "" {
		return nil, forge.RepoRef{}, errors.New("jidoka " + command + " runs inside a step, where JIDOKA_REPO is set")
	}
	repo, err := forge.ParseRepo(text)
	if err != nil {
		return nil, forge.RepoRef{}, err
	}
	token := os.Getenv(forgeauth.TokenEnv)
	if token == "" {
		return nil, forge.RepoRef{}, fmt.Errorf("jidoka %s needs the step's forge token in %s", command, forgeauth.TokenEnv)
	}
	switch kind := os.Getenv(forgeauth.KindEnv); kind {
	case forge.KindGitHub:
		return githubforge.NewStep(token), repo, nil
	case forge.KindForgejo:
		api := os.Getenv(forgeauth.APIURLEnv)
		if api == "" {
			return nil, forge.RepoRef{}, fmt.Errorf("jidoka %s on %s needs the forge's API root in %s", command, repo.Host, forgeauth.APIURLEnv)
		}
		transport, err := egress.StepTransport()
		if err != nil {
			return nil, forge.RepoRef{}, err
		}
		return forgejo.NewStep(api, token, transport), repo, nil
	default:
		return nil, forge.RepoRef{}, fmt.Errorf("%s: Jidoka cannot reach a forge of kind %q from a step", repo, kind)
	}
}

// newCheckoutCommand clones the job's repository into the current directory,
// or brings the clone of it a warm workspace holds up to date.
func newCheckoutCommand(options *commandOptions) *cobra.Command {
	var read, all bool
	var branch string
	limit := defaultMaxReadClones
	checkout := &cobra.Command{
		Use:   "checkout [--read <repository>... | --read --all | --read <repository> --branch <branch>]",
		Short: "Clone the job's repository into the current directory, inside a step",
		Long: "Clone $JIDOKA_REPO from its forge into the current directory with the step's own forge token. The " +
			"directory must be empty, unless it holds a clone of $JIDOKA_REPO already, as in a run that starts from a warm " +
			"workspace. Then the command fetches from origin and moves the branch it is on to origin's, as a fresh clone " +
			"leaves it. The step must switch to the job's branch itself.\n\n" +
			"An eval job is the only job that starts from a fixed commit ($JIDOKA_BASE_SHA). It gets a clone that ends at " +
			"that commit. The branch it is on, origin's, origin/HEAD and $JIDOKA_BASE_BRANCH on origin point at that commit. " +
			"The job's own branch on origin stays. No other branch, tag, reflog or object is left, so its agent cannot find " +
			"what the job it replays changed.\n\n" +
			"When the project has a home repository, $JIDOKA_HOME_REPO, the command clones it too, to $JIDOKA_HOME_REPO_DIR, " +
			"outside the workspace. It clones the one commit $JIDOKA_HOME_REPO_SHA, without its history. Where the forge can " +
			"narrow a token, the token for the home repository only reads.\n\n" +
			"A run in a home repository may read the projects that name it, $JIDOKA_READ_REPOS. Plain jidoka checkout clones " +
			"none of them. With --read and the names of some, the command clones those and nothing else. It clones each under " +
			"$JIDOKA_DIR at the tip of its default branch without history, and prints the path of each. It does not clone one " +
			"that is there already again. It refuses a repository that the run may not read, with the names of those it may.\n\n" +
			"With --read --all the command clones every one, several at a time. One that fails does not stop the others. The " +
			"command prints the missing ones, and jidoka agent tells its agent of them. The command fails only when it could " +
			"clone none, or when there are more than --max.\n\n" +
			"A linked job of work planned in a home repository reads the home's other projects the same way. It knows the " +
			"other linked jobs of that work, $JIDOKA_SIBLINGS. With --read <repository> --branch <branch> the command clones " +
			"the branch of one of them whose pull request is open, which holds the work that is not merged yet. It clones the " +
			"branch under $JIDOKA_DIR without history, and prints its path and then the commit it is at. It refuses any other " +
			"branch. It does not clone one that is there already again.",
		Args: func(command *cobra.Command, args []string) error {
			switch {
			case !read && (all || len(args) > 0 || command.Flags().Changed("max") || command.Flags().Changed("branch")):
				return errors.New("jidoka checkout takes repositories, --all, --max and --branch only with --read")
			case read && all == (len(args) > 0):
				return errors.New("jidoka checkout --read takes the repositories to clone, or --all")
			case command.Flags().Changed("branch") && len(args) != 1:
				return errors.New("jidoka checkout --read --branch takes one repository")
			case command.Flags().Changed("branch") && branch == "":
				return errors.New("jidoka checkout --read --branch takes the branch to clone")
			case limit < 1:
				return errors.New("--max is at least 1")
			}
			return nil
		},
		RunE: func(command *cobra.Command, args []string) error {
			if read && command.Flags().Changed("branch") {
				return checkoutBranch(command.Context(), options.stdout, args[0], branch)
			}
			if read {
				return checkoutRead(command.Context(), options.stdout, options.stderr, args, all, limit)
			}
			host, repo, err := stepForge("checkout")
			if err != nil {
				return err
			}
			base := os.Getenv("JIDOKA_BASE_SHA")
			if err := runnerv1.ValidateBaseSHA(base); err != nil {
				return err
			}
			directory, err := os.Getwd()
			if err != nil {
				return err
			}
			if holdsCloneOf(command, directory, repo) {
				if err := fetchAndSwitch(command); err != nil {
					return fmt.Errorf("update the clone of %s: %w", repo, err)
				}
			} else if err := host.Clone(command.Context(), repo, directory); err != nil {
				return fmt.Errorf("clone %s: %w", repo, err)
			}
			if base != "" {
				if err := endAt(command.Context(), base, os.Getenv("JIDOKA_BASE_BRANCH"), os.Getenv("JIDOKA_BRANCH")); err != nil {
					return fmt.Errorf("end the clone of %s at %s: %w", repo, base, err)
				}
			}
			return checkoutHome(command.Context())
		},
	}
	checkout.Flags().BoolVar(&read, "read", false, "clone repositories the run may read, and not the job's own")
	checkout.Flags().BoolVar(&all, "all", false, "with --read, clone every repository the run may read")
	checkout.Flags().IntVar(&limit, "max", limit, "with --read --all, fail when there are more repositories than this")
	checkout.Flags().StringVar(&branch, "branch", "", "with --read and one repository, clone this branch of another linked job of the same work")
	return checkout
}

// checkoutHome clones the project's home repository, when the run has one, so
// steps can read what several projects share. A run never goes on without it: an
// agent that misses the shared rules looks like one that ignored them.
func checkoutHome(ctx context.Context) error {
	name := os.Getenv(runnerv1.HomeRepoEnv)
	if name == "" {
		return nil
	}
	repo, err := forge.ParseRepo(name)
	if err != nil {
		return err
	}
	commit := os.Getenv(runnerv1.HomeRepoCommitEnv)
	if err := runnerv1.ValidateReadCommit(runnerv1.ReadRepository{Commit: commit, Home: true}); err != nil {
		return fmt.Errorf("%s, the project's home repository: %w", repo, err)
	}
	if err := cloneAt(ctx, repo, commit, os.Getenv(runnerv1.HomeRepoDirEnv)); err != nil {
		return fmt.Errorf("clone %s, the project's home repository: %w", repo, err)
	}
	return nil
}

// cloneAt leaves commit of repo in directory, without its history and on no
// branch, or the tip of its default branch when commit is empty. git gets the
// token for repo from the step's credential helper. cloneAt renames the clone
// into place whole. So a clone that is there already is complete, such as when
// a step checks out again. cloneAt keeps it when it is at commit or commit is
// empty.
func cloneAt(ctx context.Context, repo forge.RepoRef, commit, directory string) error {
	if err := runnerv1.ValidateBaseSHA(commit); err != nil {
		return err
	}
	return cloneRef(ctx, repo, commit, directory)
}

// cloneRef is cloneAt for wanted, a commit, a branch or empty for the tip of the
// default branch. The caller checked it. A clone that is there already is
// kept unless wanted is a commit it is not at.
func cloneRef(ctx context.Context, repo forge.RepoRef, wanted, directory string) error {
	commit := ""
	if runnerv1.ValidateBaseSHA(wanted) == nil {
		commit = wanted
	}
	if !filepath.IsAbs(directory) {
		return fmt.Errorf("%q is not a directory to clone to", directory)
	}
	var head strings.Builder
	if _, err := os.Stat(filepath.Join(directory, ".git")); err == nil {
		if _, err := runGit(ctx, &head, "-C", directory, "rev-parse", "HEAD"); err == nil && (commit == "" || strings.TrimSpace(head.String()) == commit) {
			return nil
		}
	}
	if wanted == "" {
		wanted = "HEAD"
	}
	parent := filepath.Dir(directory)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	partial, err := os.MkdirTemp(parent, ".partial-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(partial)
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"remote", "add", "origin", repo.CloneURL()},
		{"fetch", "--quiet", "--depth=1", "--no-tags", "origin", wanted},
		{"checkout", "--quiet", "--detach", "FETCH_HEAD"},
	} {
		if stderr, err := runGit(ctx, io.Discard, append([]string{"-C", partial}, args...)...); err != nil {
			return fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(stderr+" "+err.Error()))
		}
	}
	if err := os.RemoveAll(directory); err != nil {
		return err
	}
	return os.Rename(partial, directory)
}

// endAt leaves the clone with base and the history before it, as the
// repository was when base was the tip of its default branch. The branch the
// clone is on, origin's and origin/HEAD point at base, and so does baseBranch
// on origin when it is set. jobBranch on origin stays, since only the job's
// runs push to it. Every other ref goes, every reflog is emptied and every
// object no ref reaches is removed.
func endAt(ctx context.Context, base, baseBranch, jobBranch string) error {
	git := func(stdin string, args ...string) (string, error) {
		var stdout strings.Builder
		if stderr, err := runGitWith(ctx, strings.NewReader(stdin), &stdout, args...); err != nil {
			return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(stderr+" "+err.Error()))
		}
		return strings.TrimSpace(stdout.String()), nil
	}
	if _, err := git("", "cat-file", "-e", base+"^{commit}"); err != nil {
		// No branch reaches base any more, such as after a force-push.
		if _, err := git("", "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "origin", base); err != nil {
			return err
		}
	}
	name, err := git("", "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return errors.New("the clone is on no branch")
	}
	if _, err := git("", "switch", "--quiet", "--force-create", name, base); err != nil {
		return err
	}
	refs, err := git("", "for-each-ref", "--format=%(refname)")
	if err != nil {
		return err
	}
	kept := map[string]bool{"refs/heads/" + name: true, "refs/remotes/origin/HEAD": true, "refs/remotes/origin/" + jobBranch: true}
	var updates strings.Builder
	for _, branch := range []string{name, baseBranch} {
		if branch != "" && !kept["refs/remotes/origin/"+branch] {
			kept["refs/remotes/origin/"+branch] = true
			fmt.Fprintf(&updates, "update refs/remotes/origin/%s %s\n", branch, base)
		}
	}
	for _, ref := range strings.Fields(refs) {
		if !kept[ref] {
			fmt.Fprintf(&updates, "delete %s\n", ref)
		}
	}
	if _, err := git(updates.String(), "update-ref", "--no-deref", "--stdin"); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/" + name},
		{"reflog", "expire", "--expire=now", "--all"},
		{"gc", "--quiet", "--prune=now"},
	} {
		if _, err := git("", args...); err != nil {
			return err
		}
	}
	return nil
}

func holdsCloneOf(command *cobra.Command, directory string, repo forge.RepoRef) bool {
	var top, origin strings.Builder
	if _, err := runGit(command.Context(), &top, "rev-parse", "--show-toplevel"); err != nil {
		return false
	}
	here, err := filepath.EvalSymlinks(directory)
	if err != nil || filepath.Clean(strings.TrimSpace(top.String())) != here {
		return false
	}
	if _, err := runGit(command.Context(), &origin, "config", "--get", "remote.origin.url"); err != nil {
		return false
	}
	cloned, err := forge.ParseRepo(strings.TrimSpace(origin.String()))
	return err == nil && cloned == repo
}

func fetchAndSwitch(command *cobra.Command) error {
	var branch strings.Builder
	if _, err := runGit(command.Context(), &branch, "symbolic-ref", "--quiet", "--short", "HEAD"); err != nil {
		return errors.New("the clone is on no branch")
	}
	name := strings.TrimSpace(branch.String())
	for _, args := range [][]string{{"fetch", "--quiet", "--prune", "origin"}, {"switch", "--quiet", "--force-create", name, "origin/" + name}} {
		if stderr, err := runGit(command.Context(), io.Discard, args...); err != nil {
			return fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(stderr+" "+err.Error()))
		}
	}
	return nil
}

func newPRCommand(options *commandOptions) *cobra.Command {
	pr := &cobra.Command{
		Use:   "pr",
		Short: "Work on the job's pull request, inside a step",
	}
	var title, bodyFile string
	open := &cobra.Command{
		Use:   "open",
		Short: "Open or update the pull request for the current branch and print its URL",
		Long: "Open a ready-for-review pull request from the current branch into $JIDOKA_BASE_BRANCH, or into the " +
			"repository's default branch when that is empty. Then print its URL. When the branch already has an open pull " +
			"request, the command updates its title, body and base instead. So a second run never opens a second one.\n\n" +
			"When the agent wrote $JIDOKA_DIR/route.json, the body ends with that route: the playbook that the agent followed, " +
			"why, the principles that changed a decision and the checks it ran. When the route lists screens, the command first " +
			"force-pushes their screenshots in $JIDOKA_DIR/" + ship.ScreenshotsDir + "/ to the ref " + ship.ScreenshotsRef("$JIDOKA_JOB_ID") +
			". A Screenshots section before the route then shows each screen in light and dark, before and after.\n\n" +
			"When $JIDOKA_ISSUE names the job's issue and the body does not close it yet, a line before them links it. The " +
			"line is Closes #12, or Fixes ENG-123 for a tracker's issue, so the issue closes when the pull request merges. " +
			"Into a base that is not the default branch, the forge ignores a closing keyword. So an issue on the forge gets " +
			"Part of #12 instead. When $JIDOKA_PART_OF names the issue that the job's work is one part of, the line is Part of " +
			"acme/home#12. A closing keyword that the body puts before that issue becomes Part of too, so no single part closes it.\n\n" +
			"When $JIDOKA_STARTED_BY names who started the job, a line says so, and the command assigns a pull request that it " +
			"opens to them. When $JIDOKA_PARENT_JOB_URL links the job that started a linked job, the body's last line links it.\n\n" +
			"An eval job is the only job that starts from a fixed commit ($JIDOKA_BASE_SHA). It gets neither screenshots nor " +
			"a route, so a review or a merge gate that reads its pull request cannot tell which factory made the change.",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			host, repo, err := stepForge("pr open")
			if err != nil {
				return err
			}
			body, err := readBody(bodyFile, options)
			if err != nil {
				return err
			}
			base := os.Getenv("JIDOKA_BASE_BRANCH")
			body = ship.AddIssue(body, os.Getenv("JIDOKA_ISSUE"), base == "" || base == originDefaultBranch(command))
			body = ship.AddPartOf(body, os.Getenv("JIDOKA_PART_OF"))
			// Only an eval job starts from a fixed commit. Its pull request keeps the
			// eval blind: nothing in it says how the agent worked.
			if os.Getenv("JIDOKA_BASE_SHA") == "" {
				control := os.Getenv("JIDOKA_DIR")
				body = ship.AddScreenshots(command.Context(), body, ship.ScreenshotOptions{
					Git:     runGit,
					Log:     options.stderr,
					Control: control,
					JobID:   os.Getenv("JIDOKA_JOB_ID"),
					URL:     func(commit, file string) string { return host.RawURL(repo, commit, file) },
				})
				body = ship.AddRoute(body, control)
			}
			starter := jobStarter()
			body = ship.AddStarter(body, starter, os.Getenv("JIDOKA_JOB_ID"))
			body = ship.AddParentJob(body, os.Getenv("JIDOKA_PARENT_JOB_ID"), os.Getenv("JIDOKA_PARENT_JOB_URL"))
			branch, err := currentBranch(command)
			if err != nil {
				return err
			}
			url, err := ship.OpenPR(command.Context(), host, repo, forge.PRChange{
				Head:  branch,
				Base:  base,
				Title: strings.TrimSpace(title),
				Body:  body,
			}, starter, options.stderr)
			if err != nil {
				return fmt.Errorf("open the pull request: %w", err)
			}
			fmt.Fprintln(options.stdout, url)
			return nil
		},
	}
	open.Flags().StringVar(&title, "title", "", "the pull request's title")
	open.Flags().StringVar(&bodyFile, "body-file", "", "read the pull request's body from this file, or - for stdin")
	_ = open.MarkFlagRequired("title")
	_ = open.MarkFlagRequired("body-file")
	pr.AddCommand(open)
	return pr
}

// jobStarter is who started the job, which the runner tells only when they have
// an account on the job's forge.
func jobStarter() ship.Starter {
	return ship.Starter{Login: os.Getenv(runnerv1.StartedByEnv), Email: os.Getenv(runnerv1.StartedByEmailEnv), From: os.Getenv(runnerv1.StartedFromEnv)}
}

func readBody(path string, options *commandOptions) (string, error) {
	if path == "-" {
		var body strings.Builder
		_, err := io.Copy(&body, options.stdin)
		return body.String(), err
	}
	body, err := os.ReadFile(path)
	return string(body), err
}

// A clone records the repository's default branch as origin/HEAD.
// originDefaultBranch is empty when it is not known.
func originDefaultBranch(command *cobra.Command) string {
	var stdout strings.Builder
	if _, err := runGit(command.Context(), &stdout, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(stdout.String()), "origin/")
}

func currentBranch(command *cobra.Command) (string, error) {
	var stdout strings.Builder
	stderr, err := runGit(command.Context(), &stdout, "branch", "--show-current")
	if err != nil {
		return "", fmt.Errorf("read the current branch: %s", strings.TrimSpace(stderr+" "+err.Error()))
	}
	branch := strings.TrimSpace(stdout.String())
	if branch == "" {
		return "", errors.New("HEAD is not on a branch, so there is no branch to open a pull request for")
	}
	return branch, nil
}
