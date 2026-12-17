// Package ghclient reads and writes GitHub through the installed gh command.
// It never uses a shell.
package ghclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
)

const (
	commandTimeout           = 30 * time.Second
	commandWaitDelay         = 2 * time.Second
	maxConcurrentGHProcesses = 6
	maxErrorBytes            = 512
	maxOutputBytes           = 8 << 20

	StateOpen   = "OPEN"
	StateClosed = "CLOSED"
	StateMerged = "MERGED"

	ReviewChangesRequested = "CHANGES_REQUESTED"
)

var (
	secretPattern     = regexp.MustCompile(`(?i)(github_pat_[A-Za-z0-9_]+|gh[pousr]_[A-Za-z0-9_]+)`)
	httpStatusPattern = regexp.MustCompile(`(?i)\bhttp\s+([1-5][0-9]{2})\b`)
)

type ErrorKind string

const (
	ErrorCommand   ErrorKind = "command"
	ErrorTimeout   ErrorKind = "timeout"
	ErrorAuth      ErrorKind = "authentication"
	ErrorRateLimit ErrorKind = "rate_limit"
	ErrorMalformed ErrorKind = "malformed_output"
)

// Error is a failed gh command, with secrets removed from its detail.
type Error struct {
	Kind      ErrorKind
	Operation string
	Detail    string
	Err       error
}

func (e *Error) Error() string {
	message := "gh " + e.Operation + " failed (" + string(e.Kind) + ")"
	if e.Detail != "" {
		message += ": " + e.Detail
	}
	return message
}

func (e *Error) Unwrap() error { return e.Err }

var ghProcessSem = make(chan struct{}, maxConcurrentGHProcesses)

// Client runs the gh executable found on PATH, which reads GH_TOKEN.
type Client struct {
	executable string
	timeout    time.Duration
	sem        chan struct{}
	mu         sync.RWMutex
	token      func(ctx context.Context, repository string) (string, error)
}

func New() *Client { return &Client{executable: "gh", timeout: commandTimeout, sem: ghProcessSem} }

// WithToken gives each command a token for the repository it works on, in
// place of the process's GH_TOKEN.
func (c *Client) WithToken(token func(ctx context.Context, repository string) (string, error)) *Client {
	c.mu.Lock()
	c.token = token
	c.mu.Unlock()
	return c
}

// environment is the process's own, with GH_TOKEN replaced by a token for
// repository when the client has a token source.
func (c *Client) environment(ctx context.Context, repository string) ([]string, error) {
	c.mu.RLock()
	tokenFn := c.token
	c.mu.RUnlock()
	if tokenFn == nil || repository == "" {
		return nil, nil
	}
	token, err := tokenFn(ctx, repository)
	if err != nil {
		return nil, &Error{Kind: ErrorAuth, Operation: "get a token for " + repository, Detail: sanitize([]byte(err.Error())), Err: err}
	}
	environment := []string{}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GH_TOKEN=") && !strings.HasPrefix(entry, "GITHUB_TOKEN=") {
			environment = append(environment, entry)
		}
	}
	return append(environment, "GH_TOKEN="+token), nil
}

type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxOutputBytes {
		return 0, errors.New("gh output exceeds 8 MiB")
	}
	return b.Buffer.Write(p)
}

// run runs gh with the client's timeout, which suits an API call.
func (c *Client) run(ctx context.Context, repository, operation string, input []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	return c.runUntil(ctx, repository, operation, input, args...)
}

// runUntil runs gh until it exits or ctx ends.
func (c *Client) runUntil(ctx context.Context, repository, operation string, input []byte, args ...string) ([]byte, error) {
	sem := c.sem
	if sem == nil {
		sem = ghProcessSem
	}
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return nil, &Error{Kind: classify(ctx, nil, ctx.Err()), Operation: operation, Detail: sanitize([]byte(ctx.Err().Error())), Err: ctx.Err()}
	}
	environment, err := c.environment(ctx, repository)
	if err != nil {
		return nil, err
	}
	command := exec.CommandContext(ctx, c.executable, args...)
	command.WaitDelay = commandWaitDelay
	command.Env = environment
	if input != nil {
		command.Stdin = bytes.NewReader(input)
	}
	var stdout limitedBuffer
	var stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err = command.Run()
	if err == nil {
		return stdout.Bytes(), nil
	}
	detail := sanitize(stderr.Bytes())
	if detail == "" {
		detail = sanitize([]byte(err.Error()))
	}
	// Some commands print their answer and still exit non-zero, such as gh pr
	// checks while checks are pending, so stdout comes back with the error.
	return stdout.Bytes(), &Error{Kind: classify(ctx, stderr.Bytes(), err), Operation: operation, Detail: detail, Err: err}
}

func classify(ctx context.Context, stderr []byte, err error) ErrorKind {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return ErrorTimeout
	}
	message := strings.ToLower(string(stderr) + " " + err.Error())
	if hasRateLimitMessage(message) {
		return ErrorRateLimit
	}
	if strings.Contains(message, "authentication") || strings.Contains(message, "not logged in") || strings.Contains(message, "bad credentials") || strings.Contains(message, "http 401") {
		return ErrorAuth
	}
	return ErrorCommand
}

func hasRateLimitMessage(message string) bool {
	return strings.Contains(message, "rate limit") ||
		strings.Contains(message, "secondary rate") ||
		strings.Contains(message, "abuse detection") ||
		strings.Contains(message, "too many requests") ||
		strings.Contains(message, "http 429")
}

func sanitize(output []byte) string {
	text := secretPattern.ReplaceAllString(strings.Join(strings.Fields(string(output)), " "), "[REDACTED]")
	if len(text) > maxErrorBytes {
		text = strings.ToValidUTF8(text[:maxErrorBytes], "") + "..."
	}
	return text
}

func decode(operation string, output []byte, target any) error {
	if err := json.Unmarshal(output, target); err != nil {
		return &Error{Kind: ErrorMalformed, Operation: operation, Detail: err.Error(), Err: err}
	}
	return nil
}

func validRepository(repository string) error {
	if _, err := forge.ParseGitHubRepo(repository); err != nil {
		return fmt.Errorf("invalid GitHub repository %q", repository)
	}
	return nil
}

// IsNotFound reports whether GitHub said the thing does not exist.
func IsNotFound(err error) bool {
	var failure *Error
	return errors.As(err, &failure) && failure.Kind == ErrorCommand && strings.Contains(strings.ToLower(failure.Detail), "http 404")
}

// HTTPStatus extracts an HTTP status code reported by gh (such as "HTTP 404"),
// or 0 when the error does not carry one.
func HTTPStatus(err error) int {
	if err == nil {
		return 0
	}
	text := err.Error()
	var failure *Error
	if errors.As(err, &failure) && failure.Detail != "" {
		text = failure.Detail
	}
	match := httpStatusPattern.FindStringSubmatch(text)
	if len(match) != 2 {
		return 0
	}
	code, convErr := strconv.Atoi(match[1])
	if convErr != nil {
		return 0
	}
	return code
}

// IsRateLimit reports whether err indicates a GitHub rate limit.
func IsRateLimit(err error) bool {
	if err == nil {
		return false
	}
	var failure *Error
	if errors.As(err, &failure) && failure.Kind == ErrorRateLimit {
		return true
	}
	return hasRateLimitMessage(strings.ToLower(err.Error()))
}

// IsPermanentClientError reports whether err is a permanent GitHub 4xx client
// error that will not succeed on retry. Rate limits (429 and 403 rate limits),
// timeouts (408) and authentication failures (401) are treated as retryable.
func IsPermanentClientError(err error) bool {
	if err == nil || IsRateLimit(err) {
		return false
	}
	var failure *Error
	if errors.As(err, &failure) && failure.Kind != ErrorCommand {
		return false
	}
	status := HTTPStatus(err)
	return status >= 400 && status < 500 &&
		status != http.StatusUnauthorized &&
		status != http.StatusRequestTimeout &&
		status != http.StatusTooManyRequests
}

// IsTransient reports whether err is a temporary failure (timeout, rate limit,
// authentication error, GitHub 5xx, or network failure) that may succeed on
// retry rather than a refusal from GitHub.
func IsTransient(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	if IsRateLimit(err) {
		return true
	}
	var failure *Error
	if errors.As(err, &failure) {
		switch failure.Kind {
		case ErrorTimeout, ErrorRateLimit, ErrorAuth:
			return true
		}
	}
	status := HTTPStatus(err)
	if status >= 500 || status == http.StatusRequestTimeout || status == http.StatusTooManyRequests {
		return true
	}
	if status == 0 {
		return hasTransientTransportMessage(strings.ToLower(err.Error()))
	}
	return false
}

func hasTransientTransportMessage(message string) bool {
	for _, needle := range []string{
		"connection reset",
		"connection refused",
		"i/o timeout",
		"tls handshake timeout",
		"no such host",
		"network is unreachable",
		"unexpected eof",
		"server closed idle connection",
		"error connecting to api.github.com",
		"temporary failure in name resolution",
	} {
		if strings.Contains(message, needle) {
			return true
		}
	}
	return false
}

type Issue struct {
	Title       string          `json:"title"`
	Body        string          `json:"body"`
	PullRequest json.RawMessage `json:"pull_request"`
}

// IsPR reports whether the number belongs to a PR. GitHub lists PRs as issues.
func (i Issue) IsPR() bool { return len(i.PullRequest) > 0 && string(i.PullRequest) != "null" }

// REST sends one request to the REST API about repository: endpoint is below
// the API root, body goes on stdin as JSON when it is not nil, and the answer
// is decoded into out when out is not nil.
func (c *Client) REST(ctx context.Context, repository, operation, method, endpoint string, body, out any) error {
	if err := validRepository(repository); err != nil {
		return err
	}
	args := []string{"api", "--method", method, endpoint}
	var input []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		input, args = encoded, append(args, "--input", "-")
	}
	output, err := c.run(ctx, repository, operation, input, args...)
	if err != nil || out == nil || len(bytes.TrimSpace(output)) == 0 {
		return err
	}
	return decode(operation, output, out)
}

// Issue reads the title and text of an issue.
func (c *Client) Issue(ctx context.Context, repository string, number int) (Issue, error) {
	var issue Issue
	err := c.REST(ctx, repository, "read issue", http.MethodGet, fmt.Sprintf("repos/%s/issues/%d", repository, number), nil, &issue)
	return issue, err
}

// PostComment adds a comment to an issue or PR.
func (c *Client) PostComment(ctx context.Context, repository string, number int, body string) error {
	return c.REST(ctx, repository, "post comment", http.MethodPost, fmt.Sprintf("repos/%s/issues/%d/comments", repository, number), map[string]string{"body": body}, nil)
}

// AddLabel adds a label to an issue or PR.
func (c *Client) AddLabel(ctx context.Context, repository string, number int, label string) error {
	return c.REST(ctx, repository, "add label", http.MethodPost, fmt.Sprintf("repos/%s/issues/%d/labels", repository, number), map[string][]string{"labels": {label}}, nil)
}

// RemoveLabel removes a label from an issue or PR.
func (c *Client) RemoveLabel(ctx context.Context, repository string, number int, label string) error {
	return c.REST(ctx, repository, "remove label", http.MethodDelete, fmt.Sprintf("repos/%s/issues/%d/labels/%s", repository, number, url.PathEscape(label)), nil, nil)
}

// PRRef is the PR found for a branch.
type PRRef struct {
	Number int
	State  string
	// MergedAt and ClosedAt are zero until the PR merges or closes.
	MergedAt  time.Time
	ClosedAt  time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
	// MergeSHA is the commit SHA landed on the base branch when State is StateMerged.
	MergeSHA string
}

// FindPR returns the open PR for a branch, or otherwise the newest. PRs from
// forks are ignored, because anyone can name a fork's branch the same way.
func (c *Client) FindPR(ctx context.Context, repository, branch string) (*PRRef, error) {
	if err := validRepository(repository); err != nil {
		return nil, err
	}
	output, err := c.run(ctx, repository, "find PR", nil, "pr", "list", "--repo", repository, "--head", branch, "--state", "all", "--limit", "100", "--json", "number,state,isCrossRepository,mergedAt,closedAt,createdAt,updatedAt,mergeCommit")
	if err != nil {
		return nil, err
	}
	var candidates []struct {
		Number            int        `json:"number"`
		State             string     `json:"state"`
		IsCrossRepository bool       `json:"isCrossRepository"`
		MergedAt          *time.Time `json:"mergedAt"`
		ClosedAt          *time.Time `json:"closedAt"`
		CreatedAt         *time.Time `json:"createdAt"`
		UpdatedAt         time.Time  `json:"updatedAt"`
		MergeCommit       *struct {
			OID string `json:"oid"`
		} `json:"mergeCommit"`
	}
	if err := decode("find PR", output, &candidates); err != nil {
		return nil, err
	}
	var found *PRRef
	for _, candidate := range candidates {
		if candidate.IsCrossRepository {
			continue
		}
		reference := &PRRef{Number: candidate.Number, State: candidate.State, UpdatedAt: candidate.UpdatedAt}
		if candidate.MergedAt != nil {
			reference.MergedAt = *candidate.MergedAt
		}
		if candidate.ClosedAt != nil {
			reference.ClosedAt = *candidate.ClosedAt
		}
		if candidate.CreatedAt != nil {
			reference.CreatedAt = *candidate.CreatedAt
		}
		if reference.State == StateMerged && candidate.MergeCommit != nil {
			reference.MergeSHA = strings.TrimSpace(candidate.MergeCommit.OID)
		}
		if reference.State == StateOpen {
			return reference, nil
		}
		if found == nil || reference.Number > found.Number {
			found = reference
		}
	}
	return found, nil
}

// PullRequest is one pull request as gh pr view reports it.
type PullRequest struct {
	Number           int    `json:"number"`
	URL              string `json:"url"`
	State            string `json:"state"`
	MergeStateStatus string `json:"mergeStateStatus"`
	HeadRefOid       string `json:"headRefOid"`
}

// PullRequest reads a pull request's state, whether its branch is behind and
// its head commit.
func (c *Client) PullRequest(ctx context.Context, repository string, number int) (PullRequest, error) {
	var pr PullRequest
	if err := validRepository(repository); err != nil {
		return pr, err
	}
	output, err := c.run(ctx, repository, "read pull request", nil, "pr", "view", strconv.Itoa(number), "--repo", repository, "--json", "number,url,state,mergeStateStatus,headRefOid")
	if err != nil {
		return pr, err
	}
	return pr, decode("read pull request", output, &pr)
}

// Check is one check on a pull request's head commit. Bucket is pass, fail,
// pending, skipping or cancel.
type Check struct {
	Name   string `json:"name"`
	Bucket string `json:"bucket"`
	Link   string `json:"link"`
}

// Checks lists the checks on a pull request's head commit. A pull request
// with none has an empty list.
func (c *Client) Checks(ctx context.Context, repository string, number int) ([]Check, error) {
	return c.checks(ctx, repository, number)
}

// RequiredChecks lists the checks on a pull request's head commit that the base
// branch's rules require.
func (c *Client) RequiredChecks(ctx context.Context, repository string, number int) ([]Check, error) {
	return c.checks(ctx, repository, number, "--required")
}

// ReviewDecision is GitHub's reviewDecision for a pull request: APPROVED,
// CHANGES_REQUESTED, REVIEW_REQUIRED, or empty when no review is required.
func (c *Client) ReviewDecision(ctx context.Context, repository string, number int) (string, error) {
	if err := validRepository(repository); err != nil {
		return "", err
	}
	output, err := c.run(ctx, repository, "read review decision", nil, "pr", "view", strconv.Itoa(number), "--repo", repository, "--json", "reviewDecision")
	if err != nil {
		return "", err
	}
	var pr struct {
		ReviewDecision *string `json:"reviewDecision"`
	}
	if err := decode("read review decision", output, &pr); err != nil {
		return "", err
	}
	if pr.ReviewDecision == nil {
		return "", &Error{Kind: ErrorMalformed, Operation: "read review decision", Detail: "gh printed no reviewDecision"}
	}
	return *pr.ReviewDecision, nil
}

func (c *Client) checks(ctx context.Context, repository string, number int, flags ...string) ([]Check, error) {
	if err := validRepository(repository); err != nil {
		return nil, err
	}
	arguments := append([]string{"pr", "checks", strconv.Itoa(number), "--repo", repository, "--json", "name,bucket,link"}, flags...)
	output, err := c.run(ctx, repository, "read checks", nil, arguments...)
	var checks []Check
	if json.Unmarshal(output, &checks) == nil {
		// gh exits 8 while checks are pending, with the list on stdout.
		return checks, nil
	}
	var failure *Error
	if errors.As(err, &failure) && (strings.Contains(failure.Detail, "no checks reported") || strings.Contains(failure.Detail, "no required checks reported")) {
		return nil, nil
	}
	if err == nil {
		err = &Error{Kind: ErrorMalformed, Operation: "read checks", Detail: "gh printed no checks"}
	}
	return nil, err
}

// MergePR merges a pull request and deletes its branch, only if its head is
// still head. It uses the first of a merge commit, a squash and a rebase that
// the repository allows, or a merge commit when the settings cannot be read,
// so GitHub's answer says what is wrong. It returns the commit SHA landed on
// the base branch when GitHub reports it.
func (c *Client) MergePR(ctx context.Context, repository string, number int, head string) (string, error) {
	if err := validRepository(repository); err != nil {
		return "", err
	}
	_, err := c.run(ctx, repository, "merge pull request", nil, "pr", "merge", strconv.Itoa(number), "--repo", repository, "--"+c.mergeMethod(ctx, repository), "--delete-branch", "--match-head-commit", head)
	if err != nil {
		return "", err
	}
	return c.mergeCommitSHA(ctx, repository, number), nil
}

// ClosePR closes a pull request while it is open and deletes its branch,
// leaving a merged one and a fork's branch alone. GitHub answers 422 for a
// branch already gone, which gh pr close --delete-branch also takes as done.
func (c *Client) ClosePR(ctx context.Context, repository string, number int) error {
	if err := validRepository(repository); err != nil {
		return err
	}
	output, err := c.run(ctx, repository, "read pull request", nil, "pr", "view", strconv.Itoa(number), "--repo", repository, "--json", "state,headRefName,isCrossRepository")
	if err != nil {
		return err
	}
	var pr struct {
		State             string `json:"state"`
		HeadRefName       string `json:"headRefName"`
		IsCrossRepository bool   `json:"isCrossRepository"`
	}
	if err := decode("read pull request", output, &pr); err != nil {
		return err
	}
	if pr.State == StateMerged {
		return nil
	}
	if pr.State == StateOpen {
		if _, err := c.run(ctx, repository, "close pull request", nil, "pr", "close", strconv.Itoa(number), "--repo", repository); err != nil {
			return err
		}
	}
	if pr.IsCrossRepository {
		return nil
	}
	_, err = c.run(ctx, repository, "delete branch", nil, "api", "--method", "DELETE", fmt.Sprintf("repos/%s/git/refs/heads/%s", repository, escapeBranch(pr.HeadRefName)))
	if status := HTTPStatus(err); status == http.StatusNotFound || status == http.StatusUnprocessableEntity {
		return nil
	}
	return err
}

// escapeBranch escapes each part of a branch name for a path, keeping its
// slashes.
func escapeBranch(name string) string {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func (c *Client) mergeCommitSHA(ctx context.Context, repository string, number int) string {
	output, err := c.run(ctx, repository, "read merge commit", nil, "pr", "view", strconv.Itoa(number), "--repo", repository, "--json", "mergeCommit")
	if err != nil {
		return ""
	}
	var pr struct {
		MergeCommit *struct {
			OID string `json:"oid"`
		} `json:"mergeCommit"`
	}
	if json.Unmarshal(output, &pr) != nil || pr.MergeCommit == nil {
		return ""
	}
	return strings.TrimSpace(pr.MergeCommit.OID)
}

func (c *Client) mergeMethod(ctx context.Context, repository string) string {
	const fallback = "merge"
	output, err := c.run(ctx, repository, "read merge settings", nil, "api", "--method", "GET", "repos/"+repository)
	if err != nil {
		return fallback
	}
	var settings struct {
		AllowMergeCommit *bool `json:"allow_merge_commit"`
		AllowSquashMerge *bool `json:"allow_squash_merge"`
		AllowRebaseMerge *bool `json:"allow_rebase_merge"`
	}
	if json.Unmarshal(output, &settings) != nil {
		return fallback
	}
	for _, method := range []struct {
		name    string
		allowed *bool
	}{
		{"merge", settings.AllowMergeCommit},
		{"squash", settings.AllowSquashMerge},
		{"rebase", settings.AllowRebaseMerge},
	} {
		if method.allowed != nil && *method.allowed {
			return method.name
		}
	}
	return fallback
}

// UpdateBranch brings a pull request's branch up to date with its base.
func (c *Client) UpdateBranch(ctx context.Context, repository string, number int) error {
	if err := validRepository(repository); err != nil {
		return err
	}
	_, err := c.run(ctx, repository, "update branch", nil, "pr", "update-branch", strconv.Itoa(number), "--repo", repository)
	return err
}

// Parents lists a commit's parents.
func (c *Client) Parents(ctx context.Context, repository, sha string) ([]string, error) {
	if err := validRepository(repository); err != nil {
		return nil, err
	}
	output, err := c.run(ctx, repository, "read commit", nil, "api", "--method", "GET", fmt.Sprintf("repos/%s/git/commits/%s", repository, url.PathEscape(sha)))
	if err != nil {
		return nil, err
	}
	var commit struct {
		Parents []struct {
			SHA string `json:"sha"`
		} `json:"parents"`
	}
	if err := decode("read commit", output, &commit); err != nil {
		return nil, err
	}
	parents := make([]string, len(commit.Parents))
	for i, parent := range commit.Parents {
		parents[i] = parent.SHA
	}
	return parents, nil
}

// OnBase reports whether a PR's base branch holds a commit: whether the
// commit is the branch's head or one of its ancestors.
func (c *Client) OnBase(ctx context.Context, repository string, number int, sha string) (bool, error) {
	if err := validRepository(repository); err != nil {
		return false, err
	}
	output, err := c.run(ctx, repository, "read pull request base", nil, "pr", "view", strconv.Itoa(number), "--repo", repository, "--json", "baseRefName")
	if err != nil {
		return false, err
	}
	var pr struct {
		Base string `json:"baseRefName"`
	}
	if err := decode("read pull request base", output, &pr); err != nil {
		return false, err
	}
	output, err = c.run(ctx, repository, "compare commits", nil, "api", "--method", "GET", fmt.Sprintf("repos/%s/compare/%s...%s", repository, url.PathEscape(pr.Base), url.PathEscape(sha)))
	if err != nil {
		return false, err
	}
	// ahead_by counts the commits sha has that the base lacks.
	var comparison struct {
		AheadBy *int `json:"ahead_by"`
	}
	if err := decode("compare commits", output, &comparison); err != nil {
		return false, err
	}
	if comparison.AheadBy == nil {
		return false, &Error{Kind: ErrorMalformed, Operation: "compare commits", Detail: "no ahead_by in GitHub's answer"}
	}
	return *comparison.AheadBy == 0, nil
}

// PullDiff is a pull request's change against its base as a unified diff.
// GitHub refuses a diff too large to send, so it is never truncated.
func (c *Client) PullDiff(ctx context.Context, repository string, number int) (string, error) {
	if err := validRepository(repository); err != nil {
		return "", err
	}
	output, err := c.run(ctx, repository, "read pull request diff", nil, "pr", "diff", strconv.Itoa(number), "--repo", repository, "--color", "never")
	return string(output), err
}

// Review is one submitted review of a PR.
type Review struct {
	Login       string
	Bot         bool
	SubmittedAt time.Time
}

// Reviews lists a PR's submitted reviews, oldest first. Pending reviews,
// which only their author can see, are left out.
func (c *Client) Reviews(ctx context.Context, repository string, number int) ([]Review, error) {
	var pages [][]struct {
		User        *account   `json:"user"`
		State       string     `json:"state"`
		SubmittedAt *time.Time `json:"submitted_at"`
	}
	if err := c.pages(ctx, repository, "list reviews", fmt.Sprintf("repos/%s/pulls/%d/reviews", repository, number), &pages); err != nil {
		return nil, err
	}
	reviews := []Review{}
	for _, page := range pages {
		for _, review := range page {
			if review.State == "PENDING" || review.SubmittedAt == nil {
				continue
			}
			author := review.User.neutral()
			reviews = append(reviews, Review{Login: author.Login, Bot: author.Bot, SubmittedAt: *review.SubmittedAt})
		}
	}
	slices.SortStableFunc(reviews, func(a, b Review) int { return a.SubmittedAt.Compare(b.SubmittedAt) })
	return reviews, nil
}

// TokenScopes returns the classic token scopes reported by GitHub. Fine-grained
// tokens do not report scopes.
func (c *Client) TokenScopes(ctx context.Context) ([]string, error) {
	output, err := c.run(ctx, "", "read token scopes", nil, "api", "--method", "GET", "--include", "user")
	if err != nil {
		return nil, err
	}
	response, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(output)), nil)
	if err != nil {
		return nil, &Error{Kind: ErrorMalformed, Operation: "read token scopes", Detail: "invalid response headers"}
	}
	defer response.Body.Close()
	var scopes []string
	for _, value := range response.Header.Values("X-OAuth-Scopes") {
		for _, scope := range strings.Split(value, ",") {
			if scope = strings.TrimSpace(scope); scope != "" {
				scopes = append(scopes, scope)
			}
		}
	}
	return scopes, nil
}

// User reads the account that has login now. The caller checks the login.
func (c *Client) User(ctx context.Context, login string) (forge.Account, error) {
	return c.account(ctx, "", "users/"+url.PathEscape(login))
}

// UserByID reads the account with a numeric ID, under the login it has now.
// It uses the token for repository, or the process's own when that is empty.
// The caller checks the ID.
func (c *Client) UserByID(ctx context.Context, repository, id string) (forge.Account, error) {
	return c.account(ctx, repository, "user/"+url.PathEscape(id))
}

func (c *Client) account(ctx context.Context, repository, endpoint string) (forge.Account, error) {
	const operation = "read account"
	output, err := c.run(ctx, repository, operation, nil, "api", "--method", "GET", endpoint)
	if err != nil {
		return forge.Account{}, err
	}
	var found account
	if err := decode(operation, output, &found); err != nil {
		return forge.Account{}, err
	}
	if found.ID <= 0 || found.Login == "" {
		return forge.Account{}, &Error{Kind: ErrorMalformed, Operation: operation, Detail: "the answer names no account"}
	}
	return found.neutral(), nil
}

// Permission is GitHub's answer about the account that has a login now.
// Permission is none, read, write or admin. With Unchanged, the rest is empty.
type Permission struct {
	Permission string
	Account    forge.Account
	ETag       string
	Unchanged  bool
}

// Permission reads what the account that has login now may do on a
// repository. With an etag, it asks only whether the answer changed. GitHub
// answers 404 for a login no one has. The caller checks the login.
func (c *Client) Permission(ctx context.Context, repository, login, etag string) (Permission, error) {
	const operation = "read permission"
	if err := validRepository(repository); err != nil {
		return Permission{}, err
	}
	args := []string{"api", "--method", "GET", "--include", "repos/" + repository + "/collaborators/" + url.PathEscape(login) + "/permission"}
	if etag != "" {
		args = append(args, "-H", "If-None-Match: "+etag)
	}
	output, err := c.run(ctx, repository, operation, nil, args...)
	// gh fails on any answer but a 2xx.
	if etag != "" && HTTPStatus(err) == http.StatusNotModified {
		return Permission{Unchanged: true}, nil
	}
	if err != nil {
		return Permission{}, err
	}
	headers, body, _ := bytes.Cut(output, []byte("\r\n\r\n"))
	response, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(append(headers, "\r\n\r\n"...))), nil)
	if err != nil {
		return Permission{}, &Error{Kind: ErrorMalformed, Operation: operation, Detail: "invalid response headers"}
	}
	defer response.Body.Close()
	// role_name may be a custom role's, which says nothing of what it allows.
	// permission is always one of GitHub's own four.
	var found struct {
		Permission string   `json:"permission"`
		User       *account `json:"user"`
	}
	if err := decode(operation, body, &found); err != nil {
		return Permission{}, err
	}
	return Permission{Permission: found.Permission, Account: found.User.neutral(), ETag: response.Header.Get("ETag")}, nil
}

// Access is what a login may do on a repository and whether its default
// branch is protected.
type Access struct {
	DefaultBranch string
	Protected     bool
	// Admin is true when the login can change settings, and so get around
	// branch protection.
	Admin bool
}

// RepositoryAccess reads a repository's default branch, whether that branch
// is protected and whether the login is an admin there.
func (c *Client) RepositoryAccess(ctx context.Context, repository string) (Access, error) {
	var access Access
	if err := validRepository(repository); err != nil {
		return access, err
	}
	output, err := c.run(ctx, repository, "read repository", nil, "api", "--method", "GET", "repos/"+repository)
	if err != nil {
		return access, err
	}
	var found struct {
		DefaultBranch string `json:"default_branch"`
		Permissions   struct {
			Admin bool `json:"admin"`
		} `json:"permissions"`
	}
	if err := decode("read repository", output, &found); err != nil {
		return access, err
	}
	access.DefaultBranch, access.Admin = found.DefaultBranch, found.Permissions.Admin
	if access.DefaultBranch == "" {
		return access, &Error{Kind: ErrorMalformed, Operation: "read repository", Detail: "no default branch"}
	}
	output, err = c.run(ctx, repository, "read branch", nil, "api", "--method", "GET", "repos/"+repository+"/branches/"+url.PathEscape(access.DefaultBranch))
	if err != nil {
		return access, err
	}
	var branch struct {
		Protected bool `json:"protected"`
	}
	if err := decode("read branch", output, &branch); err != nil {
		return access, err
	}
	access.Protected = branch.Protected
	return access, nil
}

// Clone clones a repository into directory, quietly. A clone may take far
// longer than an API call, so only ctx, such as the step's own timeout, ends
// it.
func (c *Client) Clone(ctx context.Context, repository, directory string) error {
	if err := validRepository(repository); err != nil {
		return err
	}
	_, err := c.runUntil(ctx, repository, "clone repository", nil, "repo", "clone", repository, directory, "--", "--quiet")
	return err
}

// BranchPR is the pull request on a branch with what the merge step reads:
// its comments, whether each is minimized, and its labels.
type BranchPR struct {
	Number     int    `json:"number"`
	URL        string `json:"url"`
	State      string `json:"state"`
	HeadRefOid string `json:"headRefOid"`
	Comments   []struct {
		Body        string `json:"body"`
		IsMinimized bool   `json:"isMinimized"`
	} `json:"comments"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

// BranchPR reads the pull request gh picks for a branch. It is nil when the
// branch has none.
func (c *Client) BranchPR(ctx context.Context, repository, branch string) (*BranchPR, error) {
	if err := validRepository(repository); err != nil {
		return nil, err
	}
	output, err := c.run(ctx, repository, "read branch pull request", nil, "pr", "view", branch, "--repo", repository, "--json", "number,url,state,headRefOid,comments,labels")
	var failure *Error
	if errors.As(err, &failure) && strings.Contains(failure.Detail, "no pull requests found") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var pr BranchPR
	if err := decode("read branch pull request", output, &pr); err != nil {
		return nil, err
	}
	return &pr, nil
}

// CreatePR opens a ready-for-review pull request and returns its URL. An
// empty base targets the repository's default branch. The body goes on
// stdin, so it never appears in a process list.
func (c *Client) CreatePR(ctx context.Context, repository, head, base, title, body string) (string, error) {
	if err := validRepository(repository); err != nil {
		return "", err
	}
	args := []string{"pr", "create", "--repo", repository, "--head", head, "--title", title, "--body-file", "-"}
	if base != "" {
		args = append(args, "--base", base)
	}
	output, err := c.run(ctx, repository, "open pull request", []byte(body), args...)
	if err != nil {
		return "", err
	}
	return lastLine(output), nil
}

// EditPR replaces a pull request's title and body, and its base when base is
// set.
func (c *Client) EditPR(ctx context.Context, repository string, number int, base, title, body string) error {
	if err := validRepository(repository); err != nil {
		return err
	}
	args := []string{"pr", "edit", strconv.Itoa(number), "--repo", repository, "--title", title, "--body-file", "-"}
	if base != "" {
		args = append(args, "--base", base)
	}
	_, err := c.run(ctx, repository, "edit pull request", []byte(body), args...)
	return err
}

// CreateLabel creates a repository label. GitHub answers 422 with the code
// already_exists in the body gh prints when it exists, which is done.
func (c *Client) CreateLabel(ctx context.Context, repository, name, color, description string) error {
	if err := validRepository(repository); err != nil {
		return err
	}
	input, err := json.Marshal(map[string]string{"name": name, "color": color, "description": description})
	if err != nil {
		return err
	}
	output, err := c.run(ctx, repository, "create label", input, "api", "--method", "POST", "repos/"+repository+"/labels", "--input", "-")
	if HTTPStatus(err) == http.StatusUnprocessableEntity && bytes.Contains(append(output, err.Error()...), []byte("already_exists")) {
		return nil
	}
	return err
}

func lastLine(output []byte) string {
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
