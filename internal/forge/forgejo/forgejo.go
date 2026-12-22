// Package forgejo is the Forgejo forge, driven through its REST API with the
// bot account's access token.
package forgejo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
)

type Options struct {
	Host   string
	APIURL string
	Token  string
	// Handle is the bot account's login, which the token must belong to.
	Handle string
}

type Forge struct {
	options     Options
	client      *client
	permissions *forge.Permissions
}

var _ forge.Forge = (*Forge)(nil)

func New(options Options) *Forge {
	f := &Forge{options: options, client: newClient(options.APIURL, options.Token)}
	f.permissions = &forge.Permissions{Ask: f.askPermission, Public: f.public, Exists: f.exists, ReadsPrivate: f.readsPrivate, Fresh: permissionFresh}
	return f
}

func (f *Forge) FindPR(ctx context.Context, repo forge.RepoRef, branch, base string) (*forge.PR, error) {
	found, err := f.client.branchPull(ctx, repo, branch, base)
	if err != nil || found == nil {
		return nil, err
	}
	return found.reference(), nil
}

func (f *Forge) PRByNumber(ctx context.Context, repo forge.RepoRef, number int) (*forge.PR, error) {
	found, err := f.client.pull(ctx, repo, number)
	if err != nil {
		return nil, unlessNotFound(err)
	}
	return found.reference(), nil
}

// A pull request that the forge does not have is none, and no error.
func unlessNotFound(err error) error {
	if forge.IsNotFound(err) {
		return nil
	}
	return err
}

func (p pull) reference() *forge.PR {
	pr := &forge.PR{Number: p.Number, Head: p.head(), Merged: p.Merged, Closed: p.state() == forge.PRClosed, OpenedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
	if pr.Merged {
		pr.MergeSHA = p.MergeCommitSHA
		if p.MergedAt != nil {
			pr.ChangedAt = *p.MergedAt
		}
	} else if pr.Closed && p.ClosedAt != nil {
		pr.ChangedAt = *p.ClosedAt
	}
	return pr
}

// head is empty for the pull request of a fork.
func (p pull) head() string {
	if p.fromFork() {
		return ""
	}
	return p.Head.Ref
}

func (f *Forge) PullRequest(ctx context.Context, repo forge.RepoRef, number int) (forge.PullRequest, error) {
	found, err := f.client.pull(ctx, repo, number)
	if err != nil {
		return forge.PullRequest{}, err
	}
	return forge.PullRequest{
		Number:     found.Number,
		URL:        found.URL,
		State:      found.state(),
		MergeState: mergeState(found),
		HeadSHA:    found.Head.SHA,
		MergeSHA:   found.MergeCommitSHA,
	}, nil
}

// mergeState reads Forgejo's mergeable and whether the branch has every
// commit of its base. Forgejo's mergeable is false while it is still
// checking, for a draft, and for a conflict alike. Only a branch behind its
// base can conflict with it, so such a branch reads as behind, and updating
// it says whether it conflicts.
func mergeState(found pull) forge.MergeState {
	behind := found.MergeBase != "" && found.Base.SHA != "" && found.MergeBase != found.Base.SHA
	switch {
	case behind:
		return forge.MergeBehind
	case found.Mergeable:
		return forge.MergeReady
	default:
		return forge.MergeUnknown
	}
}

func (f *Forge) Checks(ctx context.Context, repo forge.RepoRef, number int) ([]forge.Check, error) {
	statuses, err := f.client.headStatuses(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	checks := make([]forge.Check, len(statuses))
	for i, status := range statuses {
		checks[i] = forge.Check{Name: status.Context, State: checkState(status.Status), Link: status.TargetURL}
	}
	return checks, nil
}

// A warning neither holds a merge nor fails the job, like GitHub's neutral, and
// a state Jidoka does not know reads as skipped.
func checkState(status string) forge.CheckState {
	switch status {
	case "success", "warning":
		return forge.CheckPass
	case "failure", "error":
		return forge.CheckFail
	case "pending":
		return forge.CheckPending
	default:
		return forge.CheckSkipped
	}
}

// mergeStyles are in the order Jidoka prefers them.
var mergeStyles = []struct {
	name    string
	allowed func(repository) bool
}{
	{"merge", func(r repository) bool { return r.AllowMerge }},
	{"rebase", func(r repository) bool { return r.AllowRebase }},
	{"rebase-merge", func(r repository) bool { return r.AllowRebaseMerge }},
	{"squash", func(r repository) bool { return r.AllowSquash }},
	{"fast-forward-only", func(r repository) bool { return r.AllowFastForward }},
}

// Forgejo merges before it deletes the branch. It refuses the request when the
// deletion fails, so a refusal of a pull request that did merge still reads as
// merged. Forgejo has no merge queue.
func (f *Forge) Merge(ctx context.Context, repo forge.RepoRef, number int, head string) (forge.MergeResult, error) {
	sha, err := f.merge(ctx, repo, number, head)
	return forge.MergeResult{MergeSHA: sha}, err
}

func (f *Forge) merge(ctx context.Context, repo forge.RepoRef, number int, head string) (string, error) {
	settings, err := f.client.repository(ctx, repo)
	if err != nil {
		return "", err
	}
	style := ""
	for _, candidate := range mergeStyles {
		if candidate.allowed(settings) {
			style = candidate.name
			break
		}
	}
	if style == "" {
		return "", forge.Classify(forge.Permanent, fmt.Errorf("%s allows no merge style Jidoka can use", repo.Path()))
	}
	request := map[string]any{"Do": style, "head_commit_id": head, "delete_branch_after_merge": true}
	err = f.client.do(ctx, http.MethodPost, fmt.Sprintf("%s/pulls/%d/merge", repoPath(repo), number), nil, request, nil)
	if err != nil && forge.IsTransient(err) {
		return "", err
	}
	merged, readErr := f.client.pull(ctx, repo, number)
	switch {
	case readErr == nil && merged.Merged:
		return merged.MergeCommitSHA, nil
	case err != nil:
		return "", err
	default:
		return "", readErr
	}
}

// Forgejo answers not found for a branch that is gone.
func (f *Forge) DeleteBranch(ctx context.Context, repo forge.RepoRef, number int) error {
	found, err := f.client.pull(ctx, repo, number)
	if err != nil || !found.Merged || found.fromFork() {
		return err
	}
	return f.deleteBranch(ctx, repo, found.Head.Ref)
}

func (f *Forge) deleteBranch(ctx context.Context, repo forge.RepoRef, branch string) error {
	err := f.client.do(ctx, http.MethodDelete, repoPath(repo)+"/branches/"+escapePath(branch), nil, nil, nil)
	if forge.IsNotFound(err) {
		return nil
	}
	return err
}

func (f *Forge) Close(ctx context.Context, repo forge.RepoRef, number int) error {
	found, err := f.client.pull(ctx, repo, number)
	if err != nil || found.Merged {
		return err
	}
	if found.state() == forge.PROpen {
		err := f.client.do(ctx, http.MethodPatch, fmt.Sprintf("%s/pulls/%d", repoPath(repo), number), nil, map[string]string{"state": "closed"}, nil)
		if err != nil {
			return err
		}
	}
	if found.fromFork() {
		return nil
	}
	return f.deleteBranch(ctx, repo, found.Head.Ref)
}

func (f *Forge) RequiredChecks(ctx context.Context, repo forge.RepoRef, number int) ([]forge.RequiredCheck, error) {
	base, err := f.base(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	return base.requiredChecks(), nil
}

func (b branch) requiredChecks() []forge.RequiredCheck {
	if !b.EnableStatusCheck {
		return nil
	}
	required := make([]forge.RequiredCheck, len(b.StatusCheckContexts))
	for i, context := range b.StatusCheckContexts {
		required[i] = forge.RequiredCheck{Name: context, Glob: true}
	}
	return required
}

func (f *Forge) base(ctx context.Context, repo forge.RepoRef, number int) (branch, error) {
	var base branch
	found, err := f.client.pull(ctx, repo, number)
	if err != nil {
		return base, err
	}
	err = f.client.do(ctx, http.MethodGet, repoPath(repo)+"/branches/"+escapePath(found.Base.Ref), nil, nil, &base)
	return base, err
}

// UnmetRules names the required checks with no run, and looks only at
// starter's own approval. Forgejo refuses a merge its branch protection holds
// back, even an admin's, unless the request asks to force it, which Merge never
// does. An approval older than the newest commit does not count as another
// person's: Forgejo may or may not count it, and does not say.
func (f *Forge) UnmetRules(ctx context.Context, repo forge.RepoRef, number int, starter forge.Account) ([]string, error) {
	base, err := f.base(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	var unmet []string
	if required := base.requiredChecks(); len(required) > 0 {
		checks, err := f.Checks(ctx, repo, number)
		if err != nil {
			return nil, err
		}
		for _, name := range forge.NotRun(required, checks) {
			unmet = append(unmet, forge.NotRunRule(name))
		}
	}
	if starter.ID == "" || base.RequiredApprovals == 0 {
		return unmet, nil
	}
	reviews, err := list[review](ctx, f.client, fmt.Sprintf("%s/pulls/%d/reviews", repoPath(repo), number), nil, maxListPages, nil)
	if err != nil {
		return nil, err
	}
	var by []string
	for _, review := range reviews {
		id := strconv.FormatInt(review.User.ID, 10)
		if review.Official && review.reviewState() == forge.ReviewApproved && (!review.Stale || id == starter.ID) {
			by = append(by, id)
		}
	}
	if forge.NeedsOtherApproval(by, base.RequiredApprovals, starter) {
		unmet = append(unmet, forge.OwnApproval)
	}
	return unmet, nil
}

// UpdateBranch merges the base into the branch, whatever update style the
// repository defaults to. So the new head's parents are the old head and the
// base's head. Forgejo allows a merge wherever it allows a rebase.
func (f *Forge) UpdateBranch(ctx context.Context, repo forge.RepoRef, number int) error {
	return f.client.do(ctx, http.MethodPost, fmt.Sprintf("%s/pulls/%d/update", repoPath(repo), number), url.Values{"style": {"merge"}}, nil, nil)
}

// Forgejo adds the stats, signature check and files unless asked not to.
func (f *Forge) Parents(ctx context.Context, repo forge.RepoRef, sha string) ([]string, error) {
	var commit struct {
		Parents []struct {
			SHA string `json:"sha"`
		} `json:"parents"`
	}
	query := url.Values{"stat": {"false"}, "verification": {"false"}, "files": {"false"}}
	if err := f.client.do(ctx, http.MethodGet, repoPath(repo)+"/git/commits/"+url.PathEscape(sha), query, nil, &commit); err != nil {
		return nil, err
	}
	parents := make([]string, len(commit.Parents))
	for i, parent := range commit.Parents {
		parents[i] = parent.SHA
	}
	return parents, nil
}

func (f *Forge) OnBase(ctx context.Context, repo forge.RepoRef, number int, sha string) (bool, error) {
	found, err := f.client.pull(ctx, repo, number)
	if err != nil {
		return false, err
	}
	var comparison struct {
		TotalCommits *int `json:"total_commits"`
	}
	path := repoPath(repo) + "/compare/" + escapePath(found.Base.Ref) + "..." + url.PathEscape(sha)
	if err := f.client.do(ctx, http.MethodGet, path, url.Values{"verification": {"false"}, "files": {"false"}}, nil, &comparison); err != nil {
		return false, err
	}
	if comparison.TotalCommits == nil {
		return false, fmt.Errorf("forgejo's comparison of %s with %s has no total_commits", found.Base.Ref, sha)
	}
	return *comparison.TotalCommits == 0, nil
}

func (f *Forge) PullDiff(ctx context.Context, repo forge.RepoRef, number int) (string, error) {
	diff, err := f.client.send(ctx, http.MethodGet, fmt.Sprintf("%s/pulls/%d.diff", repoPath(repo), number), nil, nil, "text/plain")
	return string(diff), err
}

// Forgejo has no bot accounts, so only Jidoka's own reviews count as a bot's.
func (f *Forge) Reviews(ctx context.Context, repo forge.RepoRef, number int) ([]forge.Review, error) {
	found, err := list[review](ctx, f.client, fmt.Sprintf("%s/pulls/%d/reviews", repoPath(repo), number), nil, maxListPages, nil)
	if err != nil {
		return nil, err
	}
	var reviews []forge.Review
	for _, review := range found {
		// A pending review is a draft, and a requested one is a request.
		if review.State == "PENDING" || review.State == "REQUEST_REVIEW" {
			continue
		}
		login := review.User.Login
		reviews = append(reviews, forge.Review{Login: login, Bot: f.isBot(login), SubmittedAt: review.SubmittedAt})
	}
	return reviews, nil
}

func (r review) id() string { return strconv.FormatInt(r.ID, 10) }

func (r review) reviewState() forge.ReviewState {
	switch {
	case r.Dismissed:
		return forge.ReviewCommented
	case r.State == "APPROVED":
		return forge.ReviewApproved
	case r.State == "REQUEST_CHANGES":
		return forge.ReviewChangesRequested
	default:
		return forge.ReviewCommented
	}
}

// Forgejo lists a review's comments only review by review, and an issue's
// comments without pages. Anyone's reply to a comment on the diff is among the
// comments of that comment's review.
func (f *Forge) ReviewComments(ctx context.Context, repo forge.RepoRef, number int) ([]forge.ReviewComment, error) {
	path := fmt.Sprintf("%s/pulls/%d/reviews", repoPath(repo), number)
	reviews, err := checkedList(ctx, f.client, path, nil, maxListPages, review.id, nil)
	if err != nil {
		return nil, err
	}
	comments := []forge.ReviewComment{}
	add := func(text forge.ReviewComment) {
		if strings.TrimSpace(text.Body) != "" {
			comments = append(comments, text)
		}
	}
	for _, review := range reviews {
		if review.State == "PENDING" || review.State == "REQUEST_REVIEW" {
			continue
		}
		state, posted := review.reviewState(), review.SubmittedAt
		if review.UpdatedAt.After(posted) {
			posted = review.UpdatedAt
		}
		add(forge.ReviewComment{
			ID: forge.CommentID(forge.CommentReview, review.ID), Account: f.author(review.User), Kind: forge.CommentReview, Review: state,
			Body: review.Body, URL: review.URL, At: review.SubmittedAt, PostedAt: posted,
		})
		if review.CommentsCount == 0 {
			continue
		}
		var onDiff []note
		if err := f.client.do(ctx, http.MethodGet, fmt.Sprintf("%s/%d/comments", path, review.ID), nil, nil, &onDiff); err != nil {
			return nil, err
		}
		for _, each := range onDiff {
			text := forge.ReviewComment{
				ID: forge.CommentID(forge.CommentDiff, each.ID), Account: f.author(each.User), Kind: forge.CommentDiff, Review: state,
				Path: each.Path, Line: each.Line, Body: each.Body, URL: each.URL, At: each.CreatedAt, PostedAt: posted,
			}
			if text.Line == 0 {
				text.Line = each.OldLine
			}
			if text.At.After(posted) {
				text.PostedAt = text.At
			}
			add(text)
		}
	}
	var onPR []note
	if err := f.client.do(ctx, http.MethodGet, fmt.Sprintf("%s/issues/%d/comments", repoPath(repo), number), nil, nil, &onPR); err != nil {
		return nil, err
	}
	for _, each := range onPR {
		add(forge.ReviewComment{
			ID: forge.CommentID(forge.CommentConversation, each.ID), Account: f.author(each.User), Kind: forge.CommentConversation,
			Body: each.Body, URL: each.URL, At: each.CreatedAt, PostedAt: each.CreatedAt,
		})
	}
	slices.SortStableFunc(comments, func(a, b forge.ReviewComment) int { return a.At.Compare(b.At) })
	return comments, nil
}

const ghostID = -1

// Forgejo's own accounts, such as forgejo-actions, have a negative ID, which is
// no account's to look up, and are programs.
func (f *Forge) author(u user) forge.Account {
	if u.ID == ghostID {
		return forge.Account{}
	}
	return forge.Account{ID: u.id(), Login: u.Login, Bot: u.ID < 0 || f.isBot(u.Login)}
}

// Forgejo adds files and signature checks unless asked not to.
func (f *Forge) PullCommits(ctx context.Context, repo forge.RepoRef, number int) ([]forge.Commit, error) {
	query := url.Values{"verification": {"false"}, "files": {"false"}}
	found, err := list[commit](ctx, f.client, fmt.Sprintf("%s/pulls/%d/commits", repoPath(repo), number), query, maxListPages, nil)
	if err != nil {
		return nil, err
	}
	commits := make([]forge.Commit, len(found))
	for i, each := range found {
		commits[i] = forge.Commit{SHA: each.SHA, At: each.Commit.Committer.Date, Message: each.Commit.Message, URL: each.URL}
		if each.Author != nil {
			commits[i].Login, commits[i].Bot = each.Author.Login, f.isBot(each.Author.Login)
		}
	}
	return commits, nil
}

func (f *Forge) isBot(login string) bool { return strings.EqualFold(login, f.options.Handle) }

func (f *Forge) Comment(ctx context.Context, repo forge.RepoRef, number int, body string) error {
	return f.client.comment(ctx, repo, number, forge.Mark(body))
}

func (f *Forge) AddLabel(ctx context.Context, repo forge.RepoRef, number int, label string) error {
	return f.client.addLabel(ctx, repo, number, label)
}

func (f *Forge) RemoveLabel(ctx context.Context, repo forge.RepoRef, number int, label string) error {
	return f.client.removeLabel(ctx, repo, number, label)
}

func (f *Forge) Issue(ctx context.Context, repo forge.RepoRef, number int) (forge.Issue, error) {
	found, err := f.client.issue(ctx, repo, number)
	if err != nil {
		return forge.Issue{}, err
	}
	return forge.Issue{Title: found.Title, Body: found.Body, IsPR: found.PullRequest != nil}, nil
}

func (f *Forge) Access(ctx context.Context, repo forge.RepoRef) (forge.Access, error) {
	settings, err := f.client.repository(ctx, repo)
	if err != nil {
		return forge.Access{}, err
	}
	var protection branch
	if err := f.client.do(ctx, http.MethodGet, repoPath(repo)+"/branches/"+escapePath(settings.DefaultBranch), nil, nil, &protection); err != nil {
		return forge.Access{}, err
	}
	return forge.Access{DefaultBranch: settings.DefaultBranch, Private: settings.Private || settings.Internal, Protected: protection.Protected, Admin: settings.Permissions.Admin}, nil
}

// Blobs reads the commit ref names, then each path's entry at that commit, so
// every blob ID comes from the one commit.
func (f *Forge) Blobs(ctx context.Context, repo forge.RepoRef, ref string, paths []string) (string, map[string]string, error) {
	var commit struct {
		SHA string `json:"sha"`
	}
	query := url.Values{"stat": {"false"}, "verification": {"false"}, "files": {"false"}}
	if err := f.client.do(ctx, http.MethodGet, repoPath(repo)+"/git/commits/"+url.PathEscape(ref), query, nil, &commit); err != nil {
		return "", nil, err
	}
	blobs := map[string]string{}
	for _, path := range paths {
		answer, err := f.client.send(ctx, http.MethodGet, repoPath(repo)+"/contents/"+escapePath(path), url.Values{"ref": {commit.SHA}}, nil, "application/json")
		if forge.IsNotFound(err) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		// A directory answers with the list of its entries.
		if bytes.HasPrefix(bytes.TrimSpace(answer), []byte("[")) {
			continue
		}
		var entry struct {
			Type string `json:"type"`
			SHA  string `json:"sha"`
		}
		if err := json.Unmarshal(answer, &entry); err != nil {
			return "", nil, fmt.Errorf("read Forgejo's entry for %s: %w", path, err)
		}
		if entry.Type == "file" || entry.Type == "symlink" {
			blobs[path] = entry.SHA
		}
	}
	return commit.SHA, blobs, nil
}

func (f *Forge) File(ctx context.Context, repo forge.RepoRef, commit, path string) ([]byte, error) {
	body, err := f.client.send(ctx, http.MethodGet, repoPath(repo)+"/raw/"+escapePath(path), url.Values{"ref": {commit}}, nil, "application/octet-stream")
	if forge.IsNotFound(err) {
		return nil, fmt.Errorf("%w: %s at %s", forge.ErrNoFile, path, commit)
	}
	return body, err
}

// StepToken is the bot's own token. It reaches every repository the bot
// can, and does not expire. Forgejo has no way to narrow it, so one to read code
// with can write too. There is none for ScopeRead, which must only read.
func (f *Forge) StepToken(_ context.Context, _ forge.RepoRef, scope forge.TokenScope) (string, error) {
	if scope == forge.ScopeRead {
		return "", forge.ErrNoStepToken
	}
	return f.options.Token, nil
}

func (f *Forge) ReadToken(context.Context, []forge.RepoRef) (string, error) {
	return f.options.Token, nil
}

// Identity is the account the token belongs to, which must be the handle's.
// It is read each time, so a token replaced on the server shows at once.
func (f *Forge) Identity(ctx context.Context) (forge.Identity, error) {
	var found user
	if err := f.client.do(ctx, http.MethodGet, "/user", nil, nil, &found); err != nil {
		return forge.Identity{}, err
	}
	if !strings.EqualFold(found.Login, f.options.Handle) {
		return forge.Identity{}, fmt.Errorf("the token for %s belongs to %q, not the handle %q", f.options.Host, found.Login, f.options.Handle)
	}
	identity := forge.Identity{Name: found.Login, Email: found.Email}
	if identity.Email == "" {
		identity.Email = found.Login + "@noreply." + f.options.Host
	}
	return identity, nil
}

// Forgejo answers 404 when it has no such account, or when the bot may not see
// it.
func (f *Forge) Account(ctx context.Context, login string) (forge.Account, error) {
	if !forge.ValidLogin(login) {
		return forge.Account{}, fmt.Errorf("%w: %q is not a login on %s", forge.ErrNoAccount, login, f.options.Host)
	}
	var found user
	err := f.client.do(ctx, http.MethodGet, "/users/"+url.PathEscape(login), nil, nil, &found)
	if forge.IsNotFound(err) {
		return forge.Account{}, fmt.Errorf("%w: %s has no account %s", forge.ErrNoAccount, f.options.Host, login)
	}
	if err != nil {
		return forge.Account{}, err
	}
	return found.account()
}

// AccountByID finds the account with that ID through the user search, the
// one place Forgejo's API looks a person up by ID. The search lists only
// people, so an organization's ID finds none.
func (f *Forge) AccountByID(ctx context.Context, id string) (forge.Account, error) {
	if !forge.ValidAccountID(id) {
		return forge.Account{}, fmt.Errorf("%w: %q is not an account ID", forge.ErrNoAccount, id)
	}
	var found struct {
		Data []user `json:"data"`
	}
	if err := f.client.do(ctx, http.MethodGet, "/users/search", url.Values{"uid": {id}}, nil, &found); err != nil {
		return forge.Account{}, err
	}
	for _, each := range found.Data {
		if strconv.FormatInt(each.ID, 10) == id {
			return each.account()
		}
	}
	return forge.Account{}, fmt.Errorf("%w: %s has no account with ID %s", forge.ErrNoAccount, f.options.Host, id)
}

// Credit asks for the no-reply address without the bot's token. Forgejo shows
// the person's own address to anyone signed in, and the no-reply one to anyone
// else. A server that answers only people signed in, or hides the person, has
// its default address.
func (f *Forge) Credit(ctx context.Context, _ forge.RepoRef, account forge.Account) (forge.Identity, error) {
	found, err := f.AccountByID(ctx, account.ID)
	if err != nil {
		return forge.Identity{}, err
	}
	credit := forge.Identity{Name: found.Login, Email: strings.ToLower(found.Login) + "@noreply." + hostname(f.options.Host)}
	anyone := &client{api: f.client.api, http: f.client.http}
	var shown user
	err = anyone.do(ctx, http.MethodGet, "/users/"+url.PathEscape(found.Login), nil, nil, &shown)
	if err != nil && !forge.IsPermanent(err) {
		return forge.Identity{}, err
	}
	if err == nil && strconv.FormatInt(shown.ID, 10) == found.ID && shown.Email != "" {
		credit.Email = shown.Email
	}
	return credit, nil
}

func hostname(host string) string {
	name, _, _ := strings.Cut(host, ":")
	return name
}

func (u user) account() (forge.Account, error) {
	if u.ID <= 0 || u.Login == "" {
		return forge.Account{}, errors.New("the answer from Forgejo names no account")
	}
	return forge.Account{ID: strconv.FormatInt(u.ID, 10), Login: u.Login}, nil
}

func (f *Forge) Endpoint() forge.Endpoint {
	return forge.Endpoint{Kind: forge.KindForgejo, APIURL: f.options.APIURL}
}

func (f *Forge) PRURL(repo forge.RepoRef, number int) string { return prURL(repo, number) }

func prURL(repo forge.RepoRef, number int) string {
	return fmt.Sprintf("https://%s/%s/pulls/%d", repo.Host, repo.Path(), number)
}

func (f *Forge) IssueURL(repo forge.RepoRef, number int) string { return issueURL(repo, number) }

func issueURL(repo forge.RepoRef, number int) string {
	return fmt.Sprintf("https://%s/%s/issues/%d", repo.Host, repo.Path(), number)
}

// escapePath keeps the slashes of a branch name or a file's path, as Forgejo's
// branch and file routes expect.
func (f *Forge) BranchExists(ctx context.Context, repo forge.RepoRef, name string) (bool, error) {
	var branch struct {
		Name string `json:"name"`
	}
	err := f.client.do(ctx, http.MethodGet, repoPath(repo)+"/branches/"+escapePath(name), nil, nil, &branch)
	if forge.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return branch.Name == name, nil
}

func escapePath(name string) string {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}
