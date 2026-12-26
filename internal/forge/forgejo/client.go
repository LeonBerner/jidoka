package forgejo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/platform/redirect"
)

// pageSize is how many items Tsune asks for in one page: Forgejo's default
// MAX_RESPONSE_ITEMS, the most one page holds unless a server sets it lower.
const pageSize = 50

const maxResponseBytes = 8 << 20

const requestTimeout = time.Minute

type client struct {
	api   string
	token string
	http  *http.Client
}

func newClient(api, token string) *client {
	return &client{api: strings.TrimRight(api, "/"), token: token, http: &http.Client{Timeout: requestTimeout, CheckRedirect: redirect.WithinAddress}}
}

type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("Forgejo answered %d %s", e.Status, http.StatusText(e.Status))
}

// errConflict is what a merge conflict reads as: Forgejo sends the conflict
// itself, which has no message.
var errConflict = errors.New("the branch conflicts with its base")

func (c *client) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	answer, err := c.send(ctx, method, path, query, body, "application/json")
	if err != nil {
		return err
	}
	if out != nil && len(bytes.TrimSpace(answer)) > 0 {
		if err := json.Unmarshal(answer, out); err != nil {
			return fmt.Errorf("read Forgejo's answer to %s %s: %w", method, path, err)
		}
	}
	return nil
}

// An answer over maxResponseBytes is an error, so no caller of send reads half of
// one.
func (c *client) send(ctx context.Context, method, path string, query url.Values, body any, accept string) ([]byte, error) {
	return c.sendWith(ctx, method, path, query, body, http.Header{"Accept": {accept}})
}

func (c *client) sendWith(ctx context.Context, method, path string, query url.Values, body any, header http.Header) ([]byte, error) {
	address := c.api + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, address, reader)
	if err != nil {
		return nil, err
	}
	request.Header = header
	if c.token != "" {
		request.Header.Set("Authorization", "token "+c.token)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		cause := redirect.Cause(err)
		if errors.Is(cause, redirect.ErrMethodChanges) {
			return nil, forge.Classify(forge.Permanent, fmt.Errorf("send the %s to Forgejo: %w. The repository possibly has a new name, or a proxy in front of Forgejo needs a sign-in", method, cause))
		}
		return nil, forge.Classify(forge.Transient, fmt.Errorf("reach Forgejo: %w", cause))
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return nil, forge.Classify(forge.Transient, fmt.Errorf("read Forgejo's answer: %w", err))
	}
	if response.StatusCode >= 300 {
		return nil, classify(response.StatusCode, answer)
	}
	if len(answer) > maxResponseBytes {
		return nil, fmt.Errorf("the answer from Forgejo to %s %s is over %d MiB", method, path, maxResponseBytes>>20)
	}
	return answer, nil
}

func classify(status int, answer []byte) error {
	var body struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(answer, &body)
	failure := &apiError{Status: status, Message: strings.TrimSpace(body.Message)}
	switch {
	case status == http.StatusTooManyRequests:
		return forge.Classify(forge.RateLimited, failure)
	case status == http.StatusNotFound:
		return forge.Classify(forge.NotFound, failure)
	// Forgejo says to try again later while it checks whether a branch
	// merges.
	case status == http.StatusRequestTimeout || status >= 500, failure.Message == "Please try again later":
		return forge.Classify(forge.Transient, failure)
	case status == http.StatusConflict && failure.Message == "":
		return forge.Classify(forge.Conflict, errConflict)
	case status == http.StatusConflict && strings.Contains(strings.ToLower(failure.Message), "conflict"):
		return forge.Classify(forge.Conflict, failure)
	default:
		return forge.Classify(forge.Permanent, failure)
	}
}

// list returns errLongList with the items it read.
var errLongList = errors.New("the list is longer than Tsune reads")

// maxListPages bounds a list that has no bound of its own. A server that
// ignores page sends the same page again, so every list needs a bound.
const maxListPages = 20

// list reads at most maxPages pages. A short page does not end the list, for
// two reasons. A Forgejo may hold fewer items to a page than Tsune asks for
// (its MAX_RESPONSE_ITEMS). Forgejo v11 leaves entries out of a timeline page
// after it cuts the page.
func list[T any](ctx context.Context, c *client, path string, query url.Values, maxPages int, done func(T) bool) ([]T, error) {
	return checkedList(ctx, c, path, query, maxPages, nil, done)
}

// checkedList also finds a list that moved between two pages, as
// forge.ReadPages does. It costs a second read of every page, so it is only for a
// list whose reader cannot recover an item that it missed.
func checkedList[T any](ctx context.Context, c *client, path string, query url.Values, maxPages int, id func(T) string, done func(T) bool) ([]T, error) {
	query = cloneQuery(query)
	query.Set("limit", strconv.Itoa(pageSize))
	all, more, err := forge.ReadPages(forge.Pages[T]{
		Read: func(page int) ([]T, bool, error) {
			query.Set("page", strconv.Itoa(page))
			var items []T
			err := c.do(ctx, http.MethodGet, path, query, nil, &items)
			return items, len(items) == 0, err
		},
		Max:  maxPages,
		Done: done,
		ID:   id,
	})
	if err == nil && more {
		err = errLongList
	}
	return all, err
}

func cloneQuery(query url.Values) url.Values {
	clone := url.Values{}
	for name, values := range query {
		clone[name] = append([]string(nil), values...)
	}
	return clone
}

// ParseRepo allows only characters that need no escaping in an owner or name.
func repoPath(repo forge.RepoRef) string { return "/repos/" + repo.Owner + "/" + repo.Name }

type (
	user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Email string `json:"email"`
	}

	repository struct {
		DefaultBranch string `json:"default_branch"`
		Private       bool   `json:"private"`
		// Internal means the repository is public within a private owner.
		Internal    bool   `json:"internal"`
		CloneURL    string `json:"clone_url"`
		Permissions struct {
			Admin bool `json:"admin"`
		} `json:"permissions"`
		AllowMerge       bool `json:"allow_merge_commits"`
		AllowRebase      bool `json:"allow_rebase"`
		AllowRebaseMerge bool `json:"allow_rebase_explicit"`
		AllowSquash      bool `json:"allow_squash_merge"`
		AllowFastForward bool `json:"allow_fast_forward_only_merge"`
	}

	branch struct {
		Protected         bool `json:"protected"`
		RequiredApprovals int  `json:"required_approvals"`
		// StatusCheckContexts are globs, and count only while
		// EnableStatusCheck is set.
		EnableStatusCheck   bool     `json:"enable_status_check"`
		StatusCheckContexts []string `json:"status_check_contexts"`
	}

	branchInfo struct {
		Ref    string `json:"ref"`
		SHA    string `json:"sha"`
		RepoID int64  `json:"repo_id"`
	}

	pull struct {
		Number         int        `json:"number"`
		URL            string     `json:"html_url"`
		State          string     `json:"state"`
		Merged         bool       `json:"merged"`
		Mergeable      bool       `json:"mergeable"`
		MergeBase      string     `json:"merge_base"`
		MergeCommitSHA string     `json:"merge_commit_sha"`
		Head           branchInfo `json:"head"`
		Base           branchInfo `json:"base"`
		Labels         []label    `json:"labels"`
		CreatedAt      time.Time  `json:"created_at"`
		UpdatedAt      time.Time  `json:"updated_at"`
		MergedAt       *time.Time `json:"merged_at"`
		ClosedAt       *time.Time `json:"closed_at"`
	}

	label struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}

	comment struct {
		Body string `json:"body"`
	}

	commitStatus struct {
		Context     string `json:"context"`
		Status      string `json:"status"`
		TargetURL   string `json:"target_url"`
		Description string `json:"description"`
	}

	review struct {
		ID        int64  `json:"id"`
		User      user   `json:"user"`
		State     string `json:"state"`
		Dismissed bool   `json:"dismissed"`
		// Official means the review counts towards the base branch's rules, and
		// Stale that commits were pushed after it.
		Official      bool   `json:"official"`
		Stale         bool   `json:"stale"`
		Body          string `json:"body"`
		URL           string `json:"html_url"`
		CommentsCount int    `json:"comments_count"`
		// SubmittedAt is when the review was started, whatever its name says.
		// Submitting it moves UpdatedAt.
		SubmittedAt time.Time `json:"submitted_at"`
		UpdatedAt   time.Time `json:"updated_at"`
	}

	// A line of the diff has its number in Line, or in OldLine when it was removed.
	note struct {
		ID        int64     `json:"id"`
		User      user      `json:"user"`
		Body      string    `json:"body"`
		URL       string    `json:"html_url"`
		Path      string    `json:"path"`
		Line      int       `json:"position"`
		OldLine   int       `json:"original_position"`
		CreatedAt time.Time `json:"created_at"`
	}

	commit struct {
		SHA    string `json:"sha"`
		URL    string `json:"html_url"`
		Author *user  `json:"author"`
		Commit struct {
			Message string `json:"message"`
			Author  struct {
				Date time.Time `json:"date"`
			} `json:"author"`
			Committer struct {
				Date time.Time `json:"date"`
			} `json:"committer"`
		} `json:"commit"`
		Parents []struct {
			SHA string `json:"sha"`
		} `json:"parents"`
	}

	issue struct {
		Number      int       `json:"number"`
		Title       string    `json:"title"`
		Body        string    `json:"body"`
		State       string    `json:"state"`
		URL         string    `json:"html_url"`
		User        *user     `json:"user"`
		Labels      []label   `json:"labels"`
		Assignees   []user    `json:"assignees"`
		UpdatedAt   time.Time `json:"updated_at"`
		PullRequest *struct {
			Merged bool `json:"merged"`
		} `json:"pull_request"`
	}
)

func (p pull) state() forge.PRState {
	switch {
	case p.Merged:
		return forge.PRMerged
	case p.State == "closed":
		return forge.PRClosed
	default:
		return forge.PROpen
	}
}

func (p pull) fromFork() bool { return p.Head.RepoID != p.Base.RepoID }

// branchPull finds the pull request from a branch into base. An empty base is
// the default branch, which is where CreatePR opens a pull request with no
// base. Forgejo after v15 filters by head. An older one sends every pull
// request, so branchPull checks each one too. It checks the base itself on
// every version.
func (c *client) branchPull(ctx context.Context, repo forge.RepoRef, name, base string) (*pull, error) {
	if base == "" {
		settings, err := c.repository(ctx, repo)
		if err != nil {
			return nil, err
		}
		base = settings.DefaultBranch
	}
	mine := func(p pull) bool { return p.Head.Ref == name && p.Base.Ref == base && !p.fromFork() }
	for _, state := range []string{"open", "closed"} {
		query := url.Values{"state": {state}, "head": {name}, "sort": {"recentupdate"}}
		// Open pull requests are few, so all are read, and more than
		// maxListPages pages is an error. Closed ones can be many. The
		// branch's newest was updated recently, so a few pages are enough.
		maxPages := maxListPages
		if state == "closed" {
			maxPages = 10
		}
		found, err := list(ctx, c, repoPath(repo)+"/pulls", query, maxPages, mine)
		if err != nil && (state == "open" || !errors.Is(err, errLongList)) {
			return nil, err
		}
		var newest *pull
		for _, candidate := range found {
			if mine(candidate) && (newest == nil || candidate.Number > newest.Number) {
				newest = &candidate
			}
		}
		if newest != nil {
			return newest, nil
		}
	}
	return nil, nil
}

func (c *client) repository(ctx context.Context, repo forge.RepoRef) (repository, error) {
	var found repository
	err := c.do(ctx, http.MethodGet, repoPath(repo), nil, nil, &found)
	return found, err
}

func (c *client) pull(ctx context.Context, repo forge.RepoRef, number int) (pull, error) {
	var found pull
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/pulls/%d", repoPath(repo), number), nil, nil, &found)
	return found, err
}

// Forgejo adds files and signature checks unless asked not to.
func (c *client) pullCommits(ctx context.Context, repo forge.RepoRef, number int) ([]commit, error) {
	query := url.Values{"verification": {"false"}, "files": {"false"}}
	return list[commit](ctx, c, fmt.Sprintf("%s/pulls/%d/commits", repoPath(repo), number), query, maxListPages, nil)
}

func (c *client) headStatuses(ctx context.Context, repo forge.RepoRef, number int) ([]commitStatus, error) {
	found, err := c.pull(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	var combined struct {
		Statuses []commitStatus `json:"statuses"`
	}
	path := repoPath(repo) + "/commits/" + url.PathEscape(found.Head.SHA) + "/status"
	err = c.do(ctx, http.MethodGet, path, url.Values{"limit": {"100"}}, nil, &combined)
	return combined.Statuses, err
}

func (c *client) comment(ctx context.Context, repo forge.RepoRef, number int, body string) error {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("%s/issues/%d/comments", repoPath(repo), number), nil, map[string]string{"body": body}, nil)
}

func (c *client) addLabel(ctx context.Context, repo forge.RepoRef, number int, name string) error {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("%s/issues/%d/labels", repoPath(repo), number), nil, map[string][]string{"labels": {name}}, nil)
}

func (c *client) issue(ctx context.Context, repo forge.RepoRef, number int) (issue, error) {
	var found issue
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/issues/%d", repoPath(repo), number), nil, nil, &found)
	return found, err
}

// Forgejo ignores assignees an account may not set, without an error.
func (c *client) assign(ctx context.Context, repo forge.RepoRef, number int, login string) error {
	found, err := c.issue(ctx, repo, number)
	if err != nil {
		return err
	}
	assigned := func(people []user) bool {
		return slices.ContainsFunc(people, func(on user) bool { return strings.EqualFold(on.Login, login) })
	}
	if assigned(found.Assignees) {
		return nil
	}
	logins := []string{login}
	for _, on := range found.Assignees {
		logins = append(logins, on.Login)
	}
	var answer issue
	if err := c.do(ctx, http.MethodPatch, fmt.Sprintf("%s/issues/%d", repoPath(repo), number), nil, map[string]any{"assignees": logins}, &answer); err != nil {
		return err
	}
	if !assigned(answer.Assignees) {
		return forge.Classify(forge.Permanent, fmt.Errorf("%s does not let %s be assigned in %s", repo.Host, login, repo.Path()))
	}
	return nil
}

// removeLabel uses the label's ID, since a name may hold a slash. A label that
// is not there is already off.
func (c *client) removeLabel(ctx context.Context, repo forge.RepoRef, number int, name string) error {
	found, err := c.issue(ctx, repo, number)
	if err != nil {
		return err
	}
	for _, on := range found.Labels {
		if on.Name == name {
			return c.do(ctx, http.MethodDelete, fmt.Sprintf("%s/issues/%d/labels/%d", repoPath(repo), number, on.ID), nil, nil, nil)
		}
	}
	return nil
}
