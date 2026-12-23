// Package forgetest is an in-memory forge for tests. It serves github.com, so
// stored owner/name repositories resolve to it.
package forgetest

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/LeonBerner/jidoka/internal/forge"
)

type Pull struct {
	PR       forge.PullRequest
	Checks   []forge.Check
	Required []forge.RequiredCheck
	Unmet    []string
	Starter  forge.Account
	MergeSHA string
	MergeErr error
	// Queue makes Merge put the pull request in the merge queue.
	Queue bool
	// BranchDeleted counts the calls to DeleteBranch on a merged pull
	// request.
	BranchDeleted int
	DeleteErr     error
	UpdateErr     error
	Diff          string
	DiffErr       error
	Merged        []string
	Updated       int
	Looks         int
	OnChecks      func()
	Parents       map[string][]string
	Base          []string
}

type Comment struct {
	Repo   string
	Number int
	Body   string
}

type Forge struct {
	FindPRFunc       func(ctx context.Context, repo forge.RepoRef, branch, base string) (*forge.PR, error)
	PRByNumberFunc   func(ctx context.Context, repo forge.RepoRef, number int) (*forge.PR, error)
	ReviewsFunc      func(ctx context.Context, repo forge.RepoRef, number int) ([]forge.Review, error)
	PullCommitsErr   error
	CommentFunc      func(ctx context.Context, repo forge.RepoRef, number int, body string) error
	StepTokenFunc    func(ctx context.Context, repo forge.RepoRef, scope forge.TokenScope) (string, error)
	ReadTokenFunc    func(ctx context.Context, repos []forge.RepoRef) (string, error)
	IdentityFunc     func(ctx context.Context) (forge.Identity, error)
	PermissionFunc   func(ctx context.Context, repo forge.RepoRef, account forge.Account) (forge.Permission, error)
	CheckOutputFunc  func(ctx context.Context, repo forge.RepoRef, number int, check forge.Check) (forge.CheckOutput, error)
	RerunCheckFunc   func(ctx context.Context, repo forge.RepoRef, number int, check forge.Check) error
	BlobsFunc        func(ctx context.Context, repo forge.RepoRef, ref string, paths []string) (string, map[string]string, error)
	BranchExistsFunc func(ctx context.Context, repo forge.RepoRef, name string) (bool, error)
	Steps            forge.Endpoint

	mu          sync.Mutex
	prs         map[string]forge.PR
	pulls       map[string]*Pull
	reviews     map[string][]forge.Review
	remarks     map[string][]forge.ReviewComment
	commits     map[string][]forge.Commit
	issues      map[string]forge.Issue
	access      map[string]forge.Access
	labels      map[string][]string
	accounts    map[string]string
	permissions map[string]forge.Permission
	comments    []Comment
	deleted     []string
	trees       map[string]map[string]string
	heads       map[string]string
}

var _ forge.Forge = (*Forge)(nil)

func New() *Forge {
	return &Forge{
		trees:       map[string]map[string]string{},
		heads:       map[string]string{},
		prs:         map[string]forge.PR{},
		pulls:       map[string]*Pull{},
		reviews:     map[string][]forge.Review{},
		remarks:     map[string][]forge.ReviewComment{},
		commits:     map[string][]forge.Commit{},
		issues:      map[string]forge.Issue{},
		access:      map[string]forge.Access{},
		labels:      map[string][]string{},
		accounts:    map[string]string{},
		permissions: map[string]forge.Permission{},
	}
}

func (f *Forge) Forges() forge.Forges { return forge.Forges{forge.GitHubHost: f} }

func ref(repo string) forge.RepoRef {
	parsed, err := forge.ParseRepo(repo)
	if err != nil {
		panic(err)
	}
	return parsed
}

func numbered(repo forge.RepoRef, number int) string {
	return repo.String() + "#" + strconv.Itoa(number)
}

// SetPR sets the pull request from a branch into the default branch.
func (f *Forge) SetPR(repo, branch string, pr *forge.PR) { f.SetPRInto(repo, branch, "", pr) }

// SetPRInto sets the pull request from a branch into base. The default branch
// has no name here, so a test gives the base that its job has.
func (f *Forge) SetPRInto(repo, branch, base string, pr *forge.PR) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := prKey(ref(repo), branch, base)
	if pr == nil {
		delete(f.prs, key)
		return
	}
	set := *pr
	set.Head = branch
	f.prs[key] = set
}

func prKey(repo forge.RepoRef, branch, base string) string {
	return repo.String() + " " + branch + " " + base
}

func (f *Forge) SetPull(repo string, pull *Pull) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pulls[numbered(ref(repo), pull.PR.Number)] = pull
}

func (f *Forge) SetReviews(repo string, number int, reviews ...forge.Review) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reviews[numbered(ref(repo), number)] = reviews
}

func (f *Forge) SetReviewComments(repo string, number int, comments ...forge.ReviewComment) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.remarks[numbered(ref(repo), number)] = comments
}

func (f *Forge) SetCommits(repo string, number int, commits ...forge.Commit) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commits[numbered(ref(repo), number)] = commits
}

func (f *Forge) SetIssue(repo string, number int, issue forge.Issue) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.issues[numbered(ref(repo), number)] = issue
}

func (f *Forge) SetAccess(repo string, access forge.Access) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.access[ref(repo).String()] = access
}

func (f *Forge) Comments() []Comment {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Comment(nil), f.comments...)
}

func (f *Forge) Labels(repo string, number int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.labels[numbered(ref(repo), number)]...)
}

func notFound(what string) error {
	return forge.Classify(forge.NotFound, fmt.Errorf("%s not found", what))
}

func (f *Forge) FindPR(ctx context.Context, repo forge.RepoRef, branch, base string) (*forge.PR, error) {
	if f.FindPRFunc != nil {
		return f.FindPRFunc(ctx, repo, branch, base)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	pr, ok := f.prs[prKey(repo, branch, base)]
	if !ok {
		return nil, nil
	}
	return &pr, nil
}

// PRByNumber reads only what SetPR and SetPRInto set, and never asks
// FindPRFunc.
func (f *Forge) PRByNumber(ctx context.Context, repo forge.RepoRef, number int) (*forge.PR, error) {
	if f.PRByNumberFunc != nil {
		return f.PRByNumberFunc(ctx, repo, number)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for key, pr := range f.prs {
		if pr.Number == number && strings.HasPrefix(key, repo.String()+" ") {
			return &pr, nil
		}
	}
	return nil, nil
}

func (f *Forge) pull(repo forge.RepoRef, number int) (*Pull, error) {
	pull, ok := f.pulls[numbered(repo, number)]
	if !ok {
		return nil, notFound("pull request " + numbered(repo, number))
	}
	return pull, nil
}

func (f *Forge) PullRequest(_ context.Context, repo forge.RepoRef, number int) (forge.PullRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pull, err := f.pull(repo, number)
	if err != nil {
		return forge.PullRequest{}, err
	}
	pull.Looks++
	return pull.PR, nil
}

func (f *Forge) Checks(_ context.Context, repo forge.RepoRef, number int) ([]forge.Check, error) {
	f.mu.Lock()
	pull, err := f.pull(repo, number)
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if pull.OnChecks != nil {
		pull.OnChecks()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]forge.Check(nil), pull.Checks...), nil
}

func (f *Forge) CheckOutput(ctx context.Context, repo forge.RepoRef, number int, check forge.Check) (forge.CheckOutput, error) {
	if f.CheckOutputFunc != nil {
		return f.CheckOutputFunc(ctx, repo, number, check)
	}
	return forge.CheckOutput{}, forge.ErrNoCheckOutput
}

func (f *Forge) RerunCheck(ctx context.Context, repo forge.RepoRef, number int, check forge.Check) error {
	if f.RerunCheckFunc != nil {
		return f.RerunCheckFunc(ctx, repo, number, check)
	}
	return forge.ErrCannotRerun
}

func (f *Forge) RequiredChecks(_ context.Context, repo forge.RepoRef, number int) ([]forge.RequiredCheck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pull, err := f.pull(repo, number)
	if err != nil {
		return nil, err
	}
	return append([]forge.RequiredCheck(nil), pull.Required...), nil
}

// UnmetRules gives Unmet as it is, and adds no required check with no run.
func (f *Forge) UnmetRules(_ context.Context, repo forge.RepoRef, number int, starter forge.Account) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pull, err := f.pull(repo, number)
	if err != nil {
		return nil, err
	}
	pull.Starter = starter
	return append([]string(nil), pull.Unmet...), nil
}

func (f *Forge) Merge(_ context.Context, repo forge.RepoRef, number int, head string) (forge.MergeResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pull, err := f.pull(repo, number)
	if err != nil {
		return forge.MergeResult{}, err
	}
	pull.Merged = append(pull.Merged, head)
	if pull.MergeErr != nil {
		return forge.MergeResult{}, pull.MergeErr
	}
	if pull.Queue {
		pull.PR.Queued = true
		return forge.MergeResult{Queued: true}, nil
	}
	return forge.MergeResult{MergeSHA: pull.MergeSHA}, nil
}

func (f *Forge) DeleteBranch(_ context.Context, repo forge.RepoRef, number int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	pull, err := f.pull(repo, number)
	if err != nil {
		return err
	}
	if pull.DeleteErr != nil {
		return pull.DeleteErr
	}
	if pull.PR.State == forge.PRMerged {
		pull.BranchDeleted++
	}
	return nil
}

func (f *Forge) Close(_ context.Context, repo forge.RepoRef, number int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	pull, found := f.pulls[numbered(repo, number)]
	if found && pull.PR.State == forge.PROpen {
		pull.PR.State = forge.PRClosed
	}
	for key, pr := range f.prs {
		if !strings.HasPrefix(key, repo.String()+" ") || pr.Number != number {
			continue
		}
		found = true
		if pr.Merged {
			continue
		}
		pr.Closed = true
		f.prs[key] = pr
		if branch := repo.String() + " " + pr.Head; !slices.Contains(f.deleted, branch) {
			f.deleted = append(f.deleted, branch)
		}
	}
	if !found {
		return notFound("pull request " + numbered(repo, number))
	}
	return nil
}

func (f *Forge) DeletedBranches(repo string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var branches []string
	for _, key := range f.deleted {
		if branch, ok := strings.CutPrefix(key, ref(repo).String()+" "); ok {
			branches = append(branches, branch)
		}
	}
	return branches
}

func (f *Forge) UpdateBranch(_ context.Context, repo forge.RepoRef, number int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	pull, err := f.pull(repo, number)
	if err != nil {
		return err
	}
	pull.Updated++
	return pull.UpdateErr
}

func (f *Forge) Parents(_ context.Context, repo forge.RepoRef, sha string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	prefix := repo.String() + "#"
	for key, pull := range f.pulls {
		if parents, ok := pull.Parents[sha]; ok && strings.HasPrefix(key, prefix) {
			return slices.Clone(parents), nil
		}
	}
	return nil, notFound("commit " + sha)
}

// MergedPRs finds a commit only by the MergeSHA of a merged pull request.
func (f *Forge) MergedPRs(_ context.Context, repo forge.RepoRef, commits []string) (map[string][]int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	found := map[string][]int{}
	for key, pull := range f.pulls {
		number, ok := strings.CutPrefix(key, repo.String()+"#")
		if !ok || pull.PR.State != forge.PRMerged || !slices.Contains(commits, pull.MergeSHA) {
			continue
		}
		parsed, _ := strconv.Atoi(number)
		found[pull.MergeSHA] = append(found[pull.MergeSHA], parsed)
		slices.Sort(found[pull.MergeSHA])
	}
	return found, nil
}

func (f *Forge) OnBase(_ context.Context, repo forge.RepoRef, number int, sha string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pull, err := f.pull(repo, number)
	if err != nil {
		return false, err
	}
	return slices.Contains(pull.Base, sha), nil
}

func (f *Forge) PullDiff(_ context.Context, repo forge.RepoRef, number int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pull, err := f.pull(repo, number)
	if err != nil {
		return "", err
	}
	return pull.Diff, pull.DiffErr
}

func (f *Forge) Reviews(ctx context.Context, repo forge.RepoRef, number int) ([]forge.Review, error) {
	if f.ReviewsFunc != nil {
		return f.ReviewsFunc(ctx, repo, number)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]forge.Review{}, f.reviews[numbered(repo, number)]...), nil
}

func (f *Forge) ReviewComments(_ context.Context, repo forge.RepoRef, number int) ([]forge.ReviewComment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]forge.ReviewComment{}, f.remarks[numbered(repo, number)]...), nil
}

func (f *Forge) PullCommits(_ context.Context, repo forge.RepoRef, number int) ([]forge.Commit, error) {
	if f.PullCommitsErr != nil {
		return nil, f.PullCommitsErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]forge.Commit{}, f.commits[numbered(repo, number)]...), nil
}

func (f *Forge) Comment(ctx context.Context, repo forge.RepoRef, number int, body string) error {
	body = forge.Mark(body)
	if f.CommentFunc != nil {
		if err := f.CommentFunc(ctx, repo, number, body); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments = append(f.comments, Comment{Repo: repo.String(), Number: number, Body: body})
	return nil
}

func (f *Forge) AddLabel(_ context.Context, repo forge.RepoRef, number int, label string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := numbered(repo, number)
	for _, existing := range f.labels[key] {
		if existing == label {
			return nil
		}
	}
	f.labels[key] = append(f.labels[key], label)
	return nil
}

func (f *Forge) RemoveLabel(_ context.Context, repo forge.RepoRef, number int, label string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := numbered(repo, number)
	kept := f.labels[key][:0]
	for _, existing := range f.labels[key] {
		if existing != label {
			kept = append(kept, existing)
		}
	}
	f.labels[key] = kept
	return nil
}

func (f *Forge) Issue(_ context.Context, repo forge.RepoRef, number int) (forge.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	issue, ok := f.issues[numbered(repo, number)]
	if !ok {
		return forge.Issue{}, notFound("issue " + numbered(repo, number))
	}
	return issue, nil
}

func (f *Forge) Access(_ context.Context, repo forge.RepoRef) (forge.Access, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	access, ok := f.access[repo.String()]
	if !ok {
		return forge.Access{}, notFound("repository " + repo.String())
	}
	return access, nil
}

func (f *Forge) StepToken(ctx context.Context, repo forge.RepoRef, scope forge.TokenScope) (string, error) {
	if f.StepTokenFunc != nil {
		return f.StepTokenFunc(ctx, repo, scope)
	}
	return "", forge.ErrNoStepToken
}

func (f *Forge) ReadToken(ctx context.Context, repos []forge.RepoRef) (string, error) {
	if f.ReadTokenFunc != nil {
		return f.ReadTokenFunc(ctx, repos)
	}
	return "", forge.ErrNoStepToken
}

func (f *Forge) Identity(ctx context.Context) (forge.Identity, error) {
	if f.IdentityFunc != nil {
		return f.IdentityFunc(ctx)
	}
	return forge.Identity{}, forge.ErrNoIdentity
}

func (f *Forge) SetAccount(account forge.Account) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accounts[account.ID] = account.Login
}

func (f *Forge) Account(_ context.Context, login string) (forge.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, has := range f.accounts {
		if strings.EqualFold(has, login) {
			return forge.Account{ID: id, Login: has}, nil
		}
	}
	return forge.Account{}, fmt.Errorf("%w: %s", forge.ErrNoAccount, login)
}

func (f *Forge) AccountByID(_ context.Context, id string) (forge.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	login, ok := f.accounts[id]
	if !ok {
		return forge.Account{}, fmt.Errorf("%w: ID %s", forge.ErrNoAccount, id)
	}
	return forge.Account{ID: id, Login: login}, nil
}

func (f *Forge) Credit(ctx context.Context, _ forge.RepoRef, account forge.Account) (forge.Identity, error) {
	found, err := f.AccountByID(ctx, account.ID)
	if err != nil {
		return forge.Identity{}, err
	}
	return forge.Identity{Name: found.Login, Email: found.ID + "+" + found.Login + "@users.noreply.github.com"}, nil
}

func (f *Forge) ReadsAll(ctx context.Context, repo forge.RepoRef, account forge.Account) (bool, error) {
	return f.Reads(ctx, repo, account)
}

func (f *Forge) ReadThrough(context.Context, forge.RepoRef, forge.Read) (*http.Response, error) {
	return nil, forge.ErrNoReadThrough
}

func (f *Forge) SetPermission(repo, accountID string, permission forge.Permission) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.permissions[ref(repo).String()+" "+accountID] = permission
}

func (f *Forge) Permission(ctx context.Context, repo forge.RepoRef, account forge.Account) (forge.Permission, error) {
	if f.PermissionFunc != nil {
		return f.PermissionFunc(ctx, repo, account)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if permission, ok := f.permissions[repo.String()+" "+account.ID]; ok {
		return permission, nil
	}
	return forge.PermissionNone, nil
}

func (f *Forge) Reads(ctx context.Context, repo forge.RepoRef, account forge.Account) (bool, error) {
	permission, err := f.Permission(ctx, repo, account)
	return err == nil && permission != forge.PermissionNone, err
}

func (f *Forge) Endpoint() forge.Endpoint {
	endpoint := f.Steps
	if endpoint.Kind == "" {
		endpoint.Kind = forge.KindGitHub
	}
	return endpoint
}

func (f *Forge) PRURL(repo forge.RepoRef, number int) string {
	return "https://" + repo.Host + "/" + repo.Path() + "/pull/" + strconv.Itoa(number)
}

func (f *Forge) IssueURL(repo forge.RepoRef, number int) string {
	return "https://" + repo.Host + "/" + repo.Path() + "/issues/" + strconv.Itoa(number)
}
