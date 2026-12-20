// Package github is the GitHub forge. It drives GitHub through the gh command
// and is the only package that knows gh's states and error text.
package github

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/github/internal/ghclient"
	"github.com/LeonBerner/jidoka/internal/githubapp"
)

// Forge is GitHub, reached through gh. With a GitHub App, every gh command
// uses an installation token for its repository. Runs then get their own
// tokens and commit as the app's bot account.
type Forge struct {
	client *ghclient.Client
	// rerunner runs checks again. With an app, it asks for a token that may,
	// which no other call holds.
	rerunner    *ghclient.Client
	app         *githubapp.App
	permissions *forge.Permissions
}

var _ forge.Forge = (*Forge)(nil)

// New returns the GitHub forge. app may be nil, in which case gh uses the
// process's GH_TOKEN and runs use the runner's own.
func New(app *githubapp.App) *Forge {
	f := &Forge{client: ghclient.New(), app: app}
	f.rerunner = f.client
	f.permissions = &forge.Permissions{Ask: f.askPermission, Public: f.public, Exists: f.exists, Fresh: permissionFresh}
	if app != nil {
		f.client.WithToken(app.CachedToken)
		f.rerunner = ghclient.New().WithToken(app.RerunToken)
	}
	return f
}

// Fine-grained tokens report no scopes, so TokenScopes returns none.
func TokenScopes(ctx context.Context) ([]string, error) {
	scopes, err := ghclient.New().TokenScopes(ctx)
	return scopes, classify(err)
}

func (f *Forge) FindPR(ctx context.Context, repo forge.RepoRef, branch string) (*forge.PR, error) {
	found, err := f.client.FindPR(ctx, repo.Path(), branch)
	if err != nil || found == nil {
		return nil, classify(err)
	}
	pr := &forge.PR{Number: found.Number, Closed: found.State == ghclient.StateClosed, Merged: found.State == ghclient.StateMerged, OpenedAt: found.CreatedAt, UpdatedAt: found.UpdatedAt}
	if pr.Merged {
		pr.ChangedAt = found.MergedAt
		pr.MergeSHA = found.MergeSHA
	} else if pr.Closed {
		pr.ChangedAt = found.ClosedAt
	}
	return pr, nil
}

func (f *Forge) PullRequest(ctx context.Context, repo forge.RepoRef, number int) (forge.PullRequest, error) {
	found, err := f.client.PullRequest(ctx, repo.Path(), number)
	if err != nil {
		return forge.PullRequest{}, classify(err)
	}
	return forge.PullRequest{
		Number:     found.Number,
		URL:        found.URL,
		State:      prState(found.State),
		MergeState: mergeState(found.MergeStateStatus),
		HeadSHA:    found.HeadRefOid,
	}, nil
}

func (f *Forge) Checks(ctx context.Context, repo forge.RepoRef, number int) ([]forge.Check, error) {
	found, err := f.client.Checks(ctx, repo.Path(), number)
	if err != nil {
		return nil, classify(err)
	}
	checks := make([]forge.Check, len(found))
	for i, check := range found {
		checks[i] = forge.Check{Name: check.Name, State: checkState(check.Bucket), Link: check.Link}
	}
	return checks, nil
}

func (f *Forge) CheckOutput(ctx context.Context, repo forge.RepoRef, number int, check forge.Check) (forge.CheckOutput, error) {
	output, err := f.client.CheckOutput(ctx, repo.Path(), number, check.Name, check.Link)
	return output, classify(err)
}

// RerunCheck runs a GitHub Actions job again. GitHub has no call that runs
// another app's check or a commit status again.
func (f *Forge) RerunCheck(ctx context.Context, repo forge.RepoRef, _ int, check forge.Check) error {
	err := f.rerunner.RerunJob(ctx, repo.Path(), check.Link)
	if errors.Is(err, forge.ErrCannotRerun) {
		return err
	}
	return refusal(err)
}

// UnmetRules reads the review decision and the required checks. GitHub does not
// say whether mergeStateStatus, which PullRequest reads, counts a rule that the
// account asking may bypass.
func (f *Forge) UnmetRules(ctx context.Context, repo forge.RepoRef, number int, starter forge.Account) ([]string, error) {
	var unmet []string
	decision, err := f.client.ReviewDecision(ctx, repo.Path(), number)
	if err != nil {
		return nil, classify(err)
	}
	switch decision {
	case "":
		// No review is required.
	case "APPROVED":
		if starter.ID == "" {
			break
		}
		approvals, err := f.client.Approvals(ctx, repo.Path(), number)
		if err != nil {
			return nil, classify(err)
		}
		if forge.NeedsOtherApproval(approvals.By, approvals.Required, starter) {
			unmet = append(unmet, forge.OwnApproval)
		}
	case "CHANGES_REQUESTED":
		unmet = append(unmet, "a reviewer requested changes")
	default:
		unmet = append(unmet, "it lacks a required review")
	}
	checks, err := f.client.RequiredChecks(ctx, repo.Path(), number)
	if err != nil {
		return nil, classify(err)
	}
	for _, check := range checks {
		if state := checkState(check.Bucket); state != forge.CheckPass && state != forge.CheckSkipped {
			unmet = append(unmet, fmt.Sprintf("the required check %q has not passed", check.Name))
		}
	}
	return unmet, nil
}

func (f *Forge) Merge(ctx context.Context, repo forge.RepoRef, number int, head string) (string, error) {
	sha, err := f.client.MergePR(ctx, repo.Path(), number, head)
	return sha, refusal(err)
}

func (f *Forge) Close(ctx context.Context, repo forge.RepoRef, number int) error {
	return classify(f.client.ClosePR(ctx, repo.Path(), number))
}

func (f *Forge) UpdateBranch(ctx context.Context, repo forge.RepoRef, number int) error {
	return refusal(f.client.UpdateBranch(ctx, repo.Path(), number))
}

func (f *Forge) Parents(ctx context.Context, repo forge.RepoRef, sha string) ([]string, error) {
	parents, err := f.client.Parents(ctx, repo.Path(), sha)
	return parents, classify(err)
}

func (f *Forge) OnBase(ctx context.Context, repo forge.RepoRef, number int, sha string) (bool, error) {
	on, err := f.client.OnBase(ctx, repo.Path(), number, sha)
	return on, classify(err)
}

func (f *Forge) PullDiff(ctx context.Context, repo forge.RepoRef, number int) (string, error) {
	diff, err := f.client.PullDiff(ctx, repo.Path(), number)
	return diff, classify(err)
}

func (f *Forge) Reviews(ctx context.Context, repo forge.RepoRef, number int) ([]forge.Review, error) {
	found, err := f.client.Reviews(ctx, repo.Path(), number)
	if err != nil {
		return nil, classify(err)
	}
	reviews := make([]forge.Review, len(found))
	for i, review := range found {
		reviews[i] = forge.Review(review)
	}
	return reviews, nil
}

func (f *Forge) ReviewComments(ctx context.Context, repo forge.RepoRef, number int) ([]forge.ReviewComment, error) {
	found, err := f.client.ReviewComments(ctx, repo.Path(), number)
	return found, classify(err)
}

func (f *Forge) PullCommits(ctx context.Context, repo forge.RepoRef, number int) ([]forge.Commit, error) {
	found, err := f.client.PullCommits(ctx, repo.Path(), number)
	if err != nil {
		return nil, classify(err)
	}
	commits := make([]forge.Commit, len(found))
	for i, commit := range found {
		commits[i] = forge.Commit(commit)
	}
	return commits, nil
}

func (f *Forge) Comment(ctx context.Context, repo forge.RepoRef, number int, body string) error {
	return classify(f.client.PostComment(ctx, repo.Path(), number, forge.Mark(body)))
}

func (f *Forge) AddLabel(ctx context.Context, repo forge.RepoRef, number int, label string) error {
	return classify(f.client.AddLabel(ctx, repo.Path(), number, label))
}

func (f *Forge) RemoveLabel(ctx context.Context, repo forge.RepoRef, number int, label string) error {
	return classify(f.client.RemoveLabel(ctx, repo.Path(), number, label))
}

func (f *Forge) Issue(ctx context.Context, repo forge.RepoRef, number int) (forge.Issue, error) {
	found, err := f.client.Issue(ctx, repo.Path(), number)
	if err != nil {
		return forge.Issue{}, classify(err)
	}
	return forge.Issue{Title: found.Title, Body: found.Body, IsPR: found.IsPR()}, nil
}

func (f *Forge) Access(ctx context.Context, repo forge.RepoRef) (forge.Access, error) {
	found, err := f.client.RepositoryAccess(ctx, repo.Path())
	if err != nil {
		return forge.Access{}, classify(err)
	}
	return forge.Access{DefaultBranch: found.DefaultBranch, Private: found.Private, Protected: found.Protected, Admin: found.Admin}, nil
}

// permissionFresh is how long a permission stands before GitHub is asked
// whether it changed. GitHub does not count a question whose answer is no
// against the rate limit.
const permissionFresh = time.Minute

func (f *Forge) Permission(ctx context.Context, repo forge.RepoRef, account forge.Account) (forge.Permission, error) {
	return f.permissions.Of(ctx, repo, account)
}

func (f *Forge) Reads(ctx context.Context, repo forge.RepoRef, account forge.Account) (bool, error) {
	return f.permissions.Reads(ctx, repo, account)
}

func (f *Forge) public(ctx context.Context, repo forge.RepoRef) (bool, error) {
	public, err := f.client.Public(ctx, repo.Path())
	return public, classify(err)
}

func (f *Forge) exists(ctx context.Context, repo forge.RepoRef, id string) (bool, error) {
	_, err := f.accountByID(ctx, repo, id)
	if errors.Is(err, forge.ErrNoAccount) {
		return false, nil
	}
	return err == nil, err
}

// askPermission asks GitHub, which knows accounts only by login here, and
// follows a rename. An answer about another account, which has the login now,
// is never used.
func (f *Forge) askPermission(ctx context.Context, repo forge.RepoRef, account forge.Account, etag string) (forge.PermissionAnswer, error) {
	answer, found, err := f.permissionOf(ctx, repo, account, etag)
	if found || err != nil {
		return answer, err
	}
	none := forge.PermissionAnswer{Permission: forge.PermissionNone}
	current, err := f.accountByID(ctx, repo, account.ID)
	if errors.Is(err, forge.ErrNoAccount) {
		return none, nil
	}
	if err != nil || strings.EqualFold(current.Login, account.Login) {
		// GitHub has the account, and says not found for the repository.
		return none, err
	}
	answer, found, err = f.permissionOf(ctx, repo, current, "")
	if err == nil && !found {
		return none, nil
	}
	return answer, err
}

// permissionOf is the answer for the account that has account's login now,
// and not found when that is another account or none.
func (f *Forge) permissionOf(ctx context.Context, repo forge.RepoRef, account forge.Account, etag string) (forge.PermissionAnswer, bool, error) {
	if !forge.ValidLogin(account.Login) {
		return forge.PermissionAnswer{}, false, nil
	}
	found, err := f.client.Permission(ctx, repo.Path(), account.Login, etag)
	if ghclient.IsNotFound(err) {
		return forge.PermissionAnswer{}, false, nil
	}
	if err != nil {
		return forge.PermissionAnswer{}, false, classify(err)
	}
	if found.Unchanged {
		return forge.PermissionAnswer{Unchanged: true}, true, nil
	}
	if found.Account.ID != account.ID {
		return forge.PermissionAnswer{}, false, nil
	}
	answer := forge.PermissionAnswer{Permission: forge.Permission(found.Permission), Login: found.Account.Login, ETag: found.ETag}
	if found.Permission == "admin" {
		answer.Permission = forge.PermissionWrite
	}
	return answer, true, nil
}

func (f *Forge) Blobs(ctx context.Context, repo forge.RepoRef, ref string, paths []string) (string, map[string]string, error) {
	commit, blobs, err := f.client.Blobs(ctx, repo.Path(), ref, paths)
	if err != nil {
		return "", nil, classify(err)
	}
	if commit == "" {
		return "", nil, forge.Classify(forge.NotFound, fmt.Errorf("%s has no commit %s", repo, ref))
	}
	return commit, blobs, nil
}

func (f *Forge) File(ctx context.Context, repo forge.RepoRef, commit, path string) ([]byte, error) {
	text, found, err := f.client.File(ctx, repo.Path(), commit, path)
	if err != nil {
		return nil, classify(err)
	}
	if !found {
		return nil, fmt.Errorf("%w: %s at %s", forge.ErrNoFile, path, commit)
	}
	return text, nil
}

func (f *Forge) StepToken(ctx context.Context, repo forge.RepoRef, scope forge.TokenScope) (string, error) {
	if f.app == nil {
		return "", forge.ErrNoStepToken
	}
	permissions := githubapp.Permissions
	switch scope {
	case forge.ScopeRead:
		permissions = githubapp.ReadPermissions
	case forge.ScopeReadCode:
		permissions = githubapp.ReadCode
	}
	return f.app.Token(ctx, repo.Path(), permissions)
}

func (f *Forge) ReadToken(ctx context.Context, repos []forge.RepoRef) (string, error) {
	if f.app == nil {
		return "", forge.ErrNoStepToken
	}
	paths := make([]string, len(repos))
	for index, repo := range repos {
		paths[index] = repo.Path()
	}
	return f.app.ReadToken(ctx, paths)
}

func (f *Forge) Identity(ctx context.Context) (forge.Identity, error) {
	if f.app == nil {
		return forge.Identity{}, forge.ErrNoIdentity
	}
	found, err := f.app.Identity(ctx)
	return forge.Identity{Name: found.Name, Email: found.Email}, err
}

func (f *Forge) Account(ctx context.Context, login string) (forge.Account, error) {
	if !forge.ValidLogin(login) {
		return forge.Account{}, fmt.Errorf("%w: %q is not a GitHub login", forge.ErrNoAccount, login)
	}
	found, err := f.client.User(ctx, login)
	return account(found, err, "GitHub has no account "+login)
}

func (f *Forge) AccountByID(ctx context.Context, id string) (forge.Account, error) {
	return f.accountByID(ctx, forge.RepoRef{}, id)
}

// accountByID uses the credentials for repo, or the process's own when repo is
// empty.
func (f *Forge) accountByID(ctx context.Context, repo forge.RepoRef, id string) (forge.Account, error) {
	if !forge.ValidAccountID(id) {
		return forge.Account{}, fmt.Errorf("%w: %q is not a GitHub account ID", forge.ErrNoAccount, id)
	}
	var path string
	if repo != (forge.RepoRef{}) {
		path = repo.Path()
	}
	found, err := f.client.UserByID(ctx, path, id)
	return account(found, err, "GitHub has no account with ID "+id)
}

func (f *Forge) Credit(ctx context.Context, repo forge.RepoRef, account forge.Account) (forge.Identity, error) {
	found, err := f.accountByID(ctx, repo, account.ID)
	if err != nil {
		return forge.Identity{}, err
	}
	return forge.Identity{Name: found.Login, Email: found.ID + "+" + found.Login + "@users.noreply.github.com"}, nil
}

// account reads gh's answer to a lookup. GitHub answers 404 when it has no such
// account.
func account(found forge.Account, err error, missing string) (forge.Account, error) {
	if ghclient.IsNotFound(err) {
		return forge.Account{}, fmt.Errorf("%w: %s", forge.ErrNoAccount, missing)
	}
	if err != nil {
		return forge.Account{}, classify(err)
	}
	return found, nil
}

// Endpoint is GitHub's. A GitHub App's step tokens expire. The runner's own
// token is the runner's business.
func (f *Forge) Endpoint() forge.Endpoint {
	endpoint := forge.Endpoint{Kind: forge.KindGitHub}
	if f.app != nil {
		endpoint.TokenLifetime = githubapp.TokenLifetime
	}
	return endpoint
}

func (f *Forge) PRURL(repo forge.RepoRef, number int) string { return prURL(repo, number) }

func prURL(repo forge.RepoRef, number int) string {
	return fmt.Sprintf("https://github.com/%s/pull/%d", repo.Path(), number)
}

func (f *Forge) IssueURL(repo forge.RepoRef, number int) string {
	return fmt.Sprintf("https://github.com/%s/issues/%d", repo.Path(), number)
}

func prState(state string) forge.PRState {
	switch state {
	case ghclient.StateMerged:
		return forge.PRMerged
	case ghclient.StateClosed:
		return forge.PRClosed
	default:
		return forge.PROpen
	}
}

// mergeState reads gh's mergeStateStatus. A value Jidoka does not know reads
// as MergeBlocked, so Jidoka asks GitHub to merge and reports its answer.
func mergeState(status string) forge.MergeState {
	switch status {
	case "CLEAN", "HAS_HOOKS", "UNSTABLE":
		return forge.MergeReady
	case "BEHIND":
		return forge.MergeBehind
	case "DIRTY":
		return forge.MergeConflicting
	case "UNKNOWN":
		return forge.MergeUnknown
	default:
		return forge.MergeBlocked
	}
}

// checkState reads gh's check bucket. A bucket Jidoka does not know reads as
// skipped: it neither holds a merge nor fails the job.
func checkState(bucket string) forge.CheckState {
	switch bucket {
	case "pass":
		return forge.CheckPass
	case "fail":
		return forge.CheckFail
	case "pending":
		return forge.CheckPending
	case "cancel":
		return forge.CheckCancelled
	default:
		return forge.CheckSkipped
	}
}

// A failure that fits no kind is returned as it is.
func classify(err error) error {
	switch {
	case err == nil:
		return nil
	case ghclient.IsRateLimit(err):
		return forge.Classify(forge.RateLimited, err)
	case ghclient.IsNotFound(err):
		return forge.Classify(forge.NotFound, err)
	case ghclient.IsTransient(err):
		return forge.Classify(forge.Transient, err)
	case ghclient.IsPermanentClientError(err):
		return forge.Classify(forge.Permanent, err)
	default:
		return err
	}
}

// refusal classifies a failed merge, branch update or rerun. A refusal reads as
// GitHub's own message, which the person sees in why their pull request
// stays open.
func refusal(err error) error {
	classified := classify(err)
	if classified == nil || forge.IsTransient(classified) {
		return classified
	}
	var failure *ghclient.Error
	if errors.As(err, &failure) && failure.Detail != "" {
		err = errors.New(failure.Detail)
	}
	kind := forge.KindOf(classified)
	if strings.Contains(strings.ToLower(err.Error()), "conflict") {
		kind = forge.Conflict
	}
	if kind == "" {
		return err
	}
	return forge.Classify(kind, err)
}
