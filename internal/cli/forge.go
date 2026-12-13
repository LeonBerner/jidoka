package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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

// newCheckoutCommand clones the job's repository into the current directory.
func newCheckoutCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "checkout",
		Short: "Clone the job's repository into the current directory, inside a step",
		Long: "Clone $JIDOKA_REPO from its forge into the current directory, which must be empty, with the step's own " +
			"forge token. Switching to the job's branch is up to the step.",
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
			if err := host.Clone(command.Context(), repo, directory); err != nil {
				return fmt.Errorf("clone %s: %w", repo, err)
			}
			return nil
		},
	}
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
			"title, body and base are updated instead, so running it again never opens a second one. When the job works " +
			"on an issue, $JIDOKA_ISSUE, the body gets the line that links the pull request to it, unless it already closes " +
			"it: Closes #12, so the forge closes the issue on merge, Part of #12 when the pull request does not merge into " +
			"the default branch, whose merges alone close issues, and Fixes ENG-123 for a Linear issue. When the agent wrote " +
			"$JIDOKA_DIR/route.json, the body ends with that route: the playbook it followed, why, the principles that " +
			"changed a decision and the checks it ran. When the route lists screens, their screenshots in " +
			"$JIDOKA_DIR/" + ship.ScreenshotsDir + "/ are force-pushed to the ref " + ship.ScreenshotsRef("$JIDOKA_JOB_ID") +
			" first, and a Screenshots section before the route shows each screen in light and dark.",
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
			body = linkIssue(command.Context(), host, repo, body, options.stderr)
			control := os.Getenv("JIDOKA_DIR")
			body = ship.AddScreenshots(command.Context(), body, ship.ScreenshotOptions{
				Git:     runGit,
				Log:     options.stderr,
				Control: control,
				JobID:   os.Getenv("JIDOKA_JOB_ID"),
				URL:     func(commit, file string) string { return host.RawURL(repo, commit, file) },
			})
			body = ship.AddRoute(body, control)
			branch, err := currentBranch(command)
			if err != nil {
				return err
			}
			url, err := ship.OpenPR(command.Context(), host, repo, forge.PRChange{
				Head:  branch,
				Base:  os.Getenv("JIDOKA_BASE_BRANCH"),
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

// linkIssue ends body with the line that links the pull request to $JIDOKA_ISSUE, the issue
// the job works on. Only a merge into the default branch closes an issue, so a pull request
// on the forge into $JIDOKA_BASE_BRANCH asks it which branch that is, and links the issue without
// closing it when the forge cannot say.
func linkIssue(ctx context.Context, host forge.Step, repo forge.RepoRef, body string, log io.Writer) string {
	issue := strings.TrimSpace(os.Getenv("JIDOKA_ISSUE"))
	if issue == "" {
		return body
	}
	toDefault := true
	if base := os.Getenv("JIDOKA_BASE_BRANCH"); base != "" && strings.Contains(issue, "#") {
		defaultBranch, err := host.DefaultBranch(ctx, repo)
		if err != nil {
			fmt.Fprintf(log, "jidoka: read the default branch of %s: %v; the pull request names %s without closing it\n", repo, err, issue)
		}
		toDefault = err == nil && base == defaultBranch
	}
	return ship.LinkIssue(body, issue, repo.Path(), toDefault)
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
