// Package github is the GitHub forge. It drives GitHub through the gh command
// and is the only package that knows gh's states and error text.
package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/forge/github/internal/ghclient"
	"github.com/LeonBerner/tsune/internal/githubapp"
)

type Forge struct {
	client *ghclient.Client
	// rerunner runs checks again. With an app, it asks for a token that may,
	// which no other call holds.
	rerunner    *ghclient.Client
	app         *githubapp.App
	permissions *forge.Permissions
}

var _ forge.Forge = (*Forge)(nil)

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

// WithToken makes each call that no app has a token for use token, and not the one in GH_TOKEN. An
// empty token changes nothing.
func (f *Forge) WithToken(token string) *Forge {
	f.client.WithOwnToken(token)
	f.rerunner.WithOwnToken(token)
	return f
}

// Fine-grained tokens report no scopes, so TokenScopes returns none.
func TokenScopes(ctx context.Context, token string) ([]string, error) {
	scopes, err := ghclient.New().WithOwnToken(token).TokenScopes(ctx)
	return scopes, classify(err)
}

func TokenLogin(ctx context.Context, token string) (string, error) {
	login, err := ghclient.New().WithOwnToken(token).TokenLogin(ctx)
	return login, classify(err)
}

// StoredToken reads the login that a person stored in the GitHub CLI. Call it only after they said yes.
func StoredToken(ctx context.Context) (string, error) {
	token, err := ghclient.New().StoredToken(ctx)
	return token, classify(err)
}

// RefusesToken is false for an answer that says nothing about the token, such as none at all.
func RefusesToken(err error) bool { return ghclient.IsAuthentication(err) }

func (f *Forge) FindPR(ctx context.Context, repo forge.RepoRef, branch, base string) (*forge.PR, error) {
	found, err := f.client.FindPR(ctx, repo.Path(), branch, base)
	return pullRef(found), classify(err)
}

func (f *Forge) PRByNumber(ctx context.Context, repo forge.RepoRef, number int) (*forge.PR, error) {
	found, err := f.client.PRByNumber(ctx, repo.Path(), number)
	return pullRef(found), classify(err)
}

func pullRef(found *ghclient.PRRef) *forge.PR {
	if found == nil {
		return nil
	}
	pr := &forge.PR{Number: found.Number, Head: found.Head, Closed: found.State == ghclient.StateClosed, Merged: found.State == ghclient.StateMerged, OpenedAt: found.CreatedAt, UpdatedAt: found.UpdatedAt}
	if pr.Merged {
		pr.ChangedAt = found.MergedAt
		pr.MergeSHA = found.MergeSHA
	} else if pr.Closed {
		pr.ChangedAt = found.ClosedAt
	}
	return pr
}

func (f *Forge) PullRequest(ctx context.Context, repo forge.RepoRef, number int) (forge.PullRequest, error) {
	found, err := f.client.PullRequest(ctx, repo.Path(), number)
	if err != nil {
		return forge.PullRequest{}, classify(err)
	}
	pr := forge.PullRequest{
		Number:     found.Number,
		URL:        found.URL,
		State:      prState(found.State),
		MergeState: mergeState(found.MergeStateStatus),
		HeadSHA:    found.HeadRefOid,
		Queued:     found.MergeQueue.Queued,
	}
	if found.MergeCommit != nil {
		pr.MergeSHA = found.MergeCommit.OID
	}
	// GitHub reads a pull request whose base branch has a merge queue as
	// blocked, because only the queue merges into that branch. Merge puts
	// the pull request in the queue, and UnmetRules still names the reviews
	// and checks that the rules want.
	if found.MergeQueue.Enabled && pr.MergeState == forge.MergeBlocked {
		pr.MergeState = forge.MergeReady
	}
	return pr, nil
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

// GitHub has no call that runs another app's check or a commit status again.
func (f *Forge) RerunCheck(ctx context.Context, repo forge.RepoRef, _ int, check forge.Check) error {
	err := f.rerunner.RerunJob(ctx, repo.Path(), check.Link)
	if errors.Is(err, forge.ErrCannotRerun) {
		return err
	}
	return refusal(err)
}

func (f *Forge) RequiredChecks(ctx context.Context, repo forge.RepoRef, number int) ([]forge.RequiredCheck, error) {
	names, err := f.client.RequiredCheckNames(ctx, repo.Path(), number)
	if err != nil {
		return nil, classify(err)
	}
	required := make([]forge.RequiredCheck, len(names))
	for i, name := range names {
		required[i] = forge.RequiredCheck{Name: name}
	}
	return required, nil
}

// GitHub does not say whether mergeStateStatus, which PullRequest reads,
// counts a rule that the account asking may bypass.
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
	// gh lists only the required checks that ran, so the rules name the rest.
	required, err := f.RequiredChecks(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	ran, err := f.Checks(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	for _, name := range forge.NotRun(required, ran) {
		unmet = append(unmet, forge.NotRunRule(name))
	}
	return unmet, nil
}

func (f *Forge) Merge(ctx context.Context, repo forge.RepoRef, number int, head string) (forge.MergeResult, error) {
	result, err := f.client.MergePR(ctx, repo.Path(), number, head)
	return result, refusal(err)
}

func (f *Forge) DeleteBranch(ctx context.Context, repo forge.RepoRef, number int) error {
	return classify(f.client.DeleteBranch(ctx, repo.Path(), number))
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

func (f *Forge) MergedPRs(ctx context.Context, repo forge.RepoRef, commits []string) (map[string][]int, error) {
	found, err := f.client.MergedPRs(ctx, repo.Path(), commits)
	return found, classify(err)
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

// GitHub does not count a question whose answer is no change against the
// rate limit.
const permissionFresh = time.Minute

func (f *Forge) Permission(ctx context.Context, repo forge.RepoRef, account forge.Account) (forge.Permission, error) {
	return f.permissions.Of(ctx, repo, account)
}

func (f *Forge) Reads(ctx context.Context, repo forge.RepoRef, account forge.Account) (bool, error) {
	return f.permissions.Reads(ctx, repo, account)
}

// ReadsAll goes by the permission, because GitHub lets whoever may read a
// repository read every part of it.
func (f *Forge) ReadsAll(ctx context.Context, repo forge.RepoRef, account forge.Account) (bool, error) {
	permission, err := f.Permission(ctx, repo, account)
	return err == nil && permission != forge.PermissionNone, err
}

func (f *Forge) ReadThrough(context.Context, forge.RepoRef, forge.Read) (*http.Response, error) {
	return nil, forge.ErrNoReadThrough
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

// An answer about another account, which has the login now, is never used.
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

func (f *Forge) BranchExists(ctx context.Context, repo forge.RepoRef, name string) (bool, error) {
	exists, err := f.client.BranchExists(ctx, repo.Path(), name)
	return exists, classify(err)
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

func account(found forge.Account, err error, missing string) (forge.Account, error) {
	if ghclient.IsNotFound(err) {
		return forge.Account{}, fmt.Errorf("%w: %s", forge.ErrNoAccount, missing)
	}
	if err != nil {
		return forge.Account{}, classify(err)
	}
	return found, nil
}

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

// A value Tsune does not know reads as MergeBlocked, so Tsune asks GitHub to
// merge and reports its answer.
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

// A bucket Tsune does not know reads as skipped: it neither holds a merge nor
// fails the job.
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

// A refusal keeps GitHub's own message, which the person sees.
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
