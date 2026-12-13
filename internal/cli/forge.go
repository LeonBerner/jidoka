package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgejo"
	githubforge "github.com/LeonBerner/jidoka/internal/forge/github"
	"github.com/LeonBerner/jidoka/internal/forgeauth"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/spf13/cobra"
)

// stepForge is the forge of the job's repository, $JIDOKA_REPO, chosen by
// $JIDOKA_FORGE_KIND and reached with the step's token: on Forgejo, at the
// API root in $JIDOKA_FORGE_API_URL.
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
		return forgejo.NewStep(api, token), repo, nil
	default:
		return nil, forge.RepoRef{}, fmt.Errorf("%s: Jidoka cannot reach a forge of kind %q from a step", repo, kind)
	}
}

// newCheckoutCommand clones the job's repository into the current directory,
// or brings the clone of it a warm workspace holds up to date.
func newCheckoutCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "checkout",
		Short: "Clone the job's repository into the current directory, inside a step",
		Long: "Clone $JIDOKA_REPO from its forge into the current directory with the step's own forge token. The " +
			"directory must be empty, unless it holds a clone of $JIDOKA_REPO already, as a run that starts from a warm " +
			"workspace does: then it fetches from origin and moves the branch it is on to origin's, as a fresh clone " +
			"leaves it. Switching to the job's branch is up to the step.",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			host, repo, err := stepForge("checkout")
			if err != nil {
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
				return nil
			}
			if err := host.Clone(command.Context(), repo, directory); err != nil {
				return fmt.Errorf("clone %s: %w", repo, err)
			}
			return nil
		},
	}
}

// holdsCloneOf reports whether directory is the top of a clone whose origin
// is repo.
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

// fetchAndSwitch fetches every branch from origin and moves the branch the
// clone is on to origin's.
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

// newPRCommand holds jidoka pr open, which opens the pull request for the
// current branch, or updates the one already open, and prints its URL.
func newPRCommand(options *commandOptions) *cobra.Command {
	pr := &cobra.Command{
		Use:   "pr",
		Short: "Work on the job's pull request, inside a step",
	}
	var title, bodyFile string
	open := &cobra.Command{
		Use:   "open",
		Short: "Open or update the pull request for the current branch and print its URL",
		Long: "Open a ready-for-review pull request from the current branch into $JIDOKA_BASE_BRANCH, or the repository's " +
			"default branch when it is empty, and print its URL. When the branch already has an open pull request, its " +
			"title, body and base are updated instead, so running it again never opens a second one. When the agent wrote " +
			"$JIDOKA_DIR/route.json, the body ends with that route: the playbook it followed, why, the principles that " +
			"changed a decision and the checks it ran. When the route lists screens, their screenshots in " +
			"$JIDOKA_DIR/" + ship.ScreenshotsDir + "/ are force-pushed to the ref " + ship.ScreenshotsRef("$JIDOKA_JOB_ID") +
			" first, and a Screenshots section before the route shows each screen in light and dark. When $JIDOKA_ISSUE names " +
			"the job's issue and the body does not close it yet, a line before them links it: Closes #12, or Fixes ENG-123 for " +
			"a tracker's issue, so the issue closes when the pull request merges. Into a base that is not the default branch, " +
			"where the forge ignores a closing keyword, an issue on the forge gets Part of #12 instead. An eval job, the only " +
			"job that starts from a fixed commit ($JIDOKA_BASE_SHA), gets neither screenshots nor a route, so a review or a " +
			"merge gate that reads its pull request cannot tell which factory made the change.",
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
			branch, err := currentBranch(command)
			if err != nil {
				return err
			}
			url, err := ship.OpenPR(command.Context(), host, repo, forge.PRChange{
				Head:  branch,
				Base:  base,
				Title: strings.TrimSpace(title),
				Body:  body,
			})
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

func readBody(path string, options *commandOptions) (string, error) {
	if path == "-" {
		var body strings.Builder
		_, err := io.Copy(&body, options.stdin)
		return body.String(), err
	}
	body, err := os.ReadFile(path)
	return string(body), err
}

// originDefaultBranch is the default branch of the repository the workspace
// was cloned from, which a clone records as origin/HEAD, or empty when it is
// not known.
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
