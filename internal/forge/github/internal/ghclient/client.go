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
	"io"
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

	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/platform/mask"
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

var httpStatusPattern = regexp.MustCompile(`(?i)\bhttp\s+([1-5][0-9]{2})\b`)

type ErrorKind string

const (
	ErrorCommand   ErrorKind = "command"
	ErrorTimeout   ErrorKind = "timeout"
	ErrorAuth      ErrorKind = "authentication"
	ErrorRateLimit ErrorKind = "rate_limit"
	ErrorMalformed ErrorKind = "malformed_output"
	ErrorTooLarge  ErrorKind = "output_too_large"
)

// Error has the secrets removed from its detail.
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

type Client struct {
	executable string
	timeout    time.Duration
	sem        chan struct{}
	mu         sync.RWMutex
	token      func(ctx context.Context, repository string) (string, error)
	own        string
	inStep     bool
}

func New() *Client { return &Client{executable: "gh", timeout: commandTimeout, sem: ghProcessSem} }

func (c *Client) WithToken(token func(ctx context.Context, repository string) (string, error)) *Client {
	c.mu.Lock()
	c.token = token
	c.mu.Unlock()
	return c
}

// WithOwnToken takes the place of the token in GH_TOKEN or GITHUB_TOKEN.
func (c *Client) WithOwnToken(token string) *Client {
	c.mu.Lock()
	c.own = token
	c.mu.Unlock()
	return c
}

// environment refuses a call with no token, because gh would then use the login that a person stored.
func (c *Client) environment(ctx context.Context, repository, operation string) ([]string, error) {
	c.mu.RLock()
	tokenFn, token, inherited := c.token, c.own, c.inherited()
	c.mu.RUnlock()
	switch {
	case tokenFn != nil && repository != "":
		var err error
		if token, err = tokenFn(ctx, repository); err != nil {
			return nil, &Error{Kind: ErrorAuth, Operation: "get a token for " + repository, Detail: sanitize([]byte(err.Error())), Err: err}
		}
	case token == "":
		token = forge.GitHubToken(os.Getenv)
	}
	if strings.TrimSpace(token) == "" {
		return nil, &Error{Kind: ErrorAuth, Operation: operation, Detail: "there is no GitHub token; set " + forge.GitHubTokenEnv}
	}
	return append(inherited, forge.GitHubTokenEnv+"="+token), nil
}

// InStep passes on the whole environment of a step, because gh starts git there.
func (c *Client) InStep() *Client {
	c.mu.Lock()
	c.inStep = true
	c.mu.Unlock()
	return c
}

var passedOn = regexp.MustCompile(`(?i)^(PATH|HOME|USER|LOGNAME|LANG|LC_\w+|TMPDIR|XDG_\w+|GH_CONFIG_DIR|DBUS_SESSION_BUS_ADDRESS|(HTTP|HTTPS|ALL|NO)_PROXY|(NIX_)?SSL_CERT_(FILE|DIR))=`)

// inherited has no other secret of this process, because a step on this machine can read the environment
// of gh.
func (c *Client) inherited() []string {
	return slices.DeleteFunc(os.Environ(), func(entry string) bool {
		if c.inStep {
			return strings.HasPrefix(entry, "GH_TOKEN=") || strings.HasPrefix(entry, "GITHUB_TOKEN=")
		}
		return !passedOn.MatchString(entry)
	})
}

// StoredToken is the only call that reads the login that a person stored in gh.
func (c *Client) StoredToken(ctx context.Context) (string, error) {
	const operation = "read the stored login"
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	var output limitedBuffer
	if err := c.execute(ctx, operation, c.inherited(), nil, &output, "auth", "token", "--hostname", "github.com"); err != nil {
		return "", err
	}
	token := strings.TrimSpace(output.kept.String())
	if token == "" {
		return "", &Error{Kind: ErrorMalformed, Operation: operation, Detail: "the answer has no token"}
	}
	return token, nil
}

var errTooLarge = fmt.Errorf("gh output exceeds %d MiB", maxOutputBytes>>20)

// The buffer is not embedded, because io.Copy would then write through its
// ReadFrom, past the limit.
type limitedBuffer struct {
	kept bytes.Buffer
	full bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.full || b.kept.Len()+len(p) > maxOutputBytes {
		b.full = true
		return 0, errTooLarge
	}
	return b.kept.Write(p)
}

func (c *Client) run(ctx context.Context, repository, operation string, input []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	return c.runUntil(ctx, repository, operation, input, args...)
}

func (c *Client) runUntil(ctx context.Context, repository, operation string, input []byte, args ...string) ([]byte, error) {
	// Some commands print their answer and still exit non-zero, such as gh pr
	// checks while checks are pending, so stdout comes back with the error.
	var stdout limitedBuffer
	err := c.runInto(ctx, repository, operation, input, &stdout, args...)
	if stdout.full {
		// gh dies of the closed pipe, so err may say only "signal: broken pipe".
		return nil, &Error{Kind: ErrorTooLarge, Operation: operation, Detail: errTooLarge.Error(), Err: errTooLarge}
	}
	return stdout.kept.Bytes(), err
}

func (c *Client) runInto(ctx context.Context, repository, operation string, input []byte, stdout io.Writer, args ...string) error {
	sem := c.sem
	if sem == nil {
		sem = ghProcessSem
	}
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return &Error{Kind: classify(ctx, nil, ctx.Err()), Operation: operation, Detail: sanitize([]byte(ctx.Err().Error())), Err: ctx.Err()}
	}
	environment, err := c.environment(ctx, repository, operation)
	if err != nil {
		return err
	}
	return c.execute(ctx, operation, environment, input, stdout, args...)
}

func (c *Client) execute(ctx context.Context, operation string, environment []string, input []byte, stdout io.Writer, args ...string) error {
	command := exec.CommandContext(ctx, c.executable, args...)
	command.WaitDelay = commandWaitDelay
	command.Env = environment
	if input != nil {
		command.Stdin = bytes.NewReader(input)
	}
	var stderr bytes.Buffer
	command.Stdout, command.Stderr = stdout, &stderr
	err := command.Run()
	if err == nil {
		return nil
	}
	detail := sanitize(stderr.Bytes())
	if detail == "" {
		detail = sanitize([]byte(err.Error()))
	}
	return &Error{Kind: classify(ctx, stderr.Bytes(), err), Operation: operation, Detail: detail, Err: err}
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
	text := mask.ReplaceGitHubTokens(strings.Join(strings.Fields(string(output)), " "), "[REDACTED]")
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

// splitIncluded splits what gh api --include prints.
func splitIncluded(operation string, output []byte) (http.Header, []byte, error) {
	headers, body, _ := bytes.Cut(output, []byte("\r\n\r\n"))
	response, err := http.ReadResponse(bufio.NewReader(io.MultiReader(bytes.NewReader(headers), strings.NewReader("\r\n\r\n"))), nil)
	if err != nil {
		return nil, nil, &Error{Kind: ErrorMalformed, Operation: operation, Detail: "invalid response headers"}
	}
	defer response.Body.Close()
	return response.Header, body, nil
}

func validRepository(repository string) error {
	if _, err := forge.ParseGitHubRepo(repository); err != nil {
		return fmt.Errorf("invalid GitHub repository %q", repository)
	}
	return nil
}

func IsNotFound(err error) bool {
	var failure *Error
	return errors.As(err, &failure) && failure.Kind == ErrorCommand && strings.Contains(strings.ToLower(failure.Detail), "http 404")
}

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

func IsAuthentication(err error) bool {
	var failure *Error
	return errors.As(err, &failure) && failure.Kind == ErrorAuth
}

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

// Rate limits, timeouts (408) and authentication failures (401) may succeed on
// retry, so none of them is permanent. Output over the limit would be again.
func IsPermanentClientError(err error) bool {
	if err == nil || IsRateLimit(err) {
		return false
	}
	var failure *Error
	if errors.As(err, &failure) && failure.Kind != ErrorCommand {
		return failure.Kind == ErrorTooLarge
	}
	status := HTTPStatus(err)
	return status >= 400 && status < 500 &&
		status != http.StatusUnauthorized &&
		status != http.StatusRequestTimeout &&
		status != http.StatusTooManyRequests
}

// An authentication failure counts as transient.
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

func (i Issue) IsPR() bool { return len(i.PullRequest) > 0 && string(i.PullRequest) != "null" }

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

func (c *Client) Issue(ctx context.Context, repository string, number int) (Issue, error) {
	var issue Issue
	err := c.REST(ctx, repository, "read issue", http.MethodGet, fmt.Sprintf("repos/%s/issues/%d", repository, number), nil, &issue)
	return issue, err
}

func (c *Client) PostComment(ctx context.Context, repository string, number int, body string) error {
	return c.REST(ctx, repository, "post comment", http.MethodPost, fmt.Sprintf("repos/%s/issues/%d/comments", repository, number), map[string]string{"body": body}, nil)
}

func (c *Client) AddLabel(ctx context.Context, repository string, number int, label string) error {
	return c.REST(ctx, repository, "add label", http.MethodPost, fmt.Sprintf("repos/%s/issues/%d/labels", repository, number), map[string][]string{"labels": {label}}, nil)
}

func (c *Client) RemoveLabel(ctx context.Context, repository string, number int, label string) error {
	return c.REST(ctx, repository, "remove label", http.MethodDelete, fmt.Sprintf("repos/%s/issues/%d/labels/%s", repository, number, url.PathEscape(label)), nil, nil)
}

// Assign reports whether GitHub assigned login. GitHub leaves out an account
// it cannot assign without an error.
func (c *Client) Assign(ctx context.Context, repository string, number int, login string) (bool, error) {
	var issue struct {
		Assignees []account `json:"assignees"`
	}
	err := c.REST(ctx, repository, "assign", http.MethodPost, fmt.Sprintf("repos/%s/issues/%d/assignees", repository, number), map[string][]string{"assignees": {login}}, &issue)
	return slices.ContainsFunc(issue.Assignees, func(on account) bool { return strings.EqualFold(on.Login, login) }), err
}

type PRRef struct {
	Number int
	// Head is empty for the pull request of a fork.
	Head      string
	State     string
	MergedAt  time.Time
	ClosedAt  time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
	MergeSHA  string
}

const prRefFields = "number,state,headRefName,isCrossRepository,mergedAt,closedAt,createdAt,updatedAt,mergeCommit"

type prCandidate struct {
	Number            int        `json:"number"`
	State             string     `json:"state"`
	HeadRefName       string     `json:"headRefName"`
	IsCrossRepository bool       `json:"isCrossRepository"`
	MergedAt          *time.Time `json:"mergedAt"`
	ClosedAt          *time.Time `json:"closedAt"`
	CreatedAt         *time.Time `json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
	MergeCommit       *struct {
		OID string `json:"oid"`
	} `json:"mergeCommit"`
}

func (p prCandidate) reference() *PRRef {
	reference := &PRRef{Number: p.Number, State: p.State, UpdatedAt: p.UpdatedAt}
	if !p.IsCrossRepository {
		reference.Head = p.HeadRefName
	}
	if p.MergedAt != nil {
		reference.MergedAt = *p.MergedAt
	}
	if p.ClosedAt != nil {
		reference.ClosedAt = *p.ClosedAt
	}
	if p.CreatedAt != nil {
		reference.CreatedAt = *p.CreatedAt
	}
	if reference.State == StateMerged && p.MergeCommit != nil {
		reference.MergeSHA = strings.TrimSpace(p.MergeCommit.OID)
	}
	return reference
}

// FindPR finds the pull request from branch into base. An empty base is the
// default branch, which is where gh opens a pull request with no base. PRs
// from forks are ignored, because anyone can name a fork's branch the same
// way.
func (c *Client) FindPR(ctx context.Context, repository, branch, base string) (*PRRef, error) {
	if err := validRepository(repository); err != nil {
		return nil, err
	}
	if base == "" {
		var err error
		if base, err = c.defaultBranch(ctx, repository); err != nil {
			return nil, err
		}
	}
	output, err := c.run(ctx, repository, "find PR", nil, "pr", "list", "--repo", repository, "--head", branch, "--base", base, "--state", "all", "--limit", "100", "--json", prRefFields)
	if err != nil {
		return nil, err
	}
	var candidates []prCandidate
	if err := decode("find PR", output, &candidates); err != nil {
		return nil, err
	}
	var found *PRRef
	for _, candidate := range candidates {
		if candidate.IsCrossRepository {
			continue
		}
		reference := candidate.reference()
		reference.Head = branch
		if reference.State == StateOpen {
			return reference, nil
		}
		if found == nil || reference.Number > found.Number {
			found = reference
		}
	}
	return found, nil
}

// PRByNumber is nil when the repository has no pull request with that number.
func (c *Client) PRByNumber(ctx context.Context, repository string, number int) (*PRRef, error) {
	var found prCandidate
	if ok, err := c.viewPR(ctx, repository, number, prRefFields, &found); !ok {
		return nil, err
	}
	return found.reference(), nil
}

func (c *Client) viewPR(ctx context.Context, repository string, number int, fields string, into any) (bool, error) {
	const operation = "read pull request"
	if err := validRepository(repository); err != nil {
		return false, err
	}
	output, err := c.run(ctx, repository, operation, nil, "pr", "view", strconv.Itoa(number), "--repo", repository, "--json", fields)
	var failure *Error
	if errors.As(err, &failure) && strings.Contains(failure.Detail, "Could not resolve to a PullRequest") {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, decode(operation, output, into)
}

type PullRequest struct {
	Number           int    `json:"number"`
	URL              string `json:"url"`
	State            string `json:"state"`
	MergeStateStatus string `json:"mergeStateStatus"`
	HeadRefOid       string `json:"headRefOid"`
	MergeCommit      *struct {
		OID string `json:"oid"`
	} `json:"mergeCommit"`
	// MergeQueue is read only for an open pull request.
	MergeQueue MergeQueue `json:"-"`
}

func (c *Client) PullRequest(ctx context.Context, repository string, number int) (PullRequest, error) {
	var pr PullRequest
	if err := validRepository(repository); err != nil {
		return pr, err
	}
	output, err := c.run(ctx, repository, "read pull request", nil, "pr", "view", strconv.Itoa(number), "--repo", repository, "--json", "number,url,state,mergeStateStatus,headRefOid,mergeCommit")
	if err != nil {
		return pr, err
	}
	if err := decode("read pull request", output, &pr); err != nil {
		return pr, err
	}
	if pr.State == StateOpen {
		pr.MergeQueue, err = c.MergeQueue(ctx, repository, number)
	}
	return pr, err
}

// Bucket is pass, fail, pending, skipping or cancel.
type Check struct {
	Name   string `json:"name"`
	Bucket string `json:"bucket"`
	Link   string `json:"link"`
}

func (c *Client) Checks(ctx context.Context, repository string, number int) ([]Check, error) {
	return c.checks(ctx, repository, number)
}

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

// GitHub answers 422 for a branch already gone, which gh pr close
// --delete-branch also takes as done.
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
	return c.deleteBranch(ctx, repository, pr.HeadRefName)
}

// BranchExists asks for the ref and not for the branch. GitHub answers for a
// branch by its old name after a rename, but not for its ref.
func (c *Client) BranchExists(ctx context.Context, repository, name string) (bool, error) {
	var found struct {
		Ref string `json:"ref"`
	}
	err := c.REST(ctx, repository, "read branch", http.MethodGet, fmt.Sprintf("repos/%s/git/ref/heads/%s", repository, escapeBranch(name)), nil, &found)
	if IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return found.Ref == "refs/heads/"+name, nil
}

func escapeBranch(name string) string {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func (c *Client) UpdateBranch(ctx context.Context, repository string, number int) error {
	if err := validRepository(repository); err != nil {
		return err
	}
	_, err := c.run(ctx, repository, "update branch", nil, "pr", "update-branch", strconv.Itoa(number), "--repo", repository)
	return err
}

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

func (c *Client) OnBase(ctx context.Context, repository string, number int, sha string) (bool, error) {
	if err := validRepository(repository); err != nil {
		return false, err
	}
	base, err := c.baseBranch(ctx, repository, number)
	if err != nil {
		return false, err
	}
	output, err := c.run(ctx, repository, "compare commits", nil, "api", "--method", "GET", fmt.Sprintf("repos/%s/compare/%s...%s", repository, url.PathEscape(base), url.PathEscape(sha)))
	if err != nil {
		return false, err
	}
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

// PullDiff never truncates a diff. GitHub refuses to send one over 20,000 lines,
// and one over maxOutputBytes is an ErrorTooLarge.
func (c *Client) PullDiff(ctx context.Context, repository string, number int) (string, error) {
	if err := validRepository(repository); err != nil {
		return "", err
	}
	output, err := c.run(ctx, repository, "read pull request diff", nil, "pr", "diff", strconv.Itoa(number), "--repo", repository, "--color", "never")
	return string(output), err
}

type Review struct {
	Login       string
	Bot         bool
	SubmittedAt time.Time
}

// Pending reviews, which only their author can see, are left out.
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

// TokenLogin asks github.com only, because the token is for no other host.
func (c *Client) TokenLogin(ctx context.Context) (string, error) {
	const operation = "read the account of the token"
	output, err := c.run(ctx, "", operation, nil, "api", "--hostname", "github.com", "--method", "GET", "user")
	if err != nil {
		return "", err
	}
	var found struct {
		Login string `json:"login"`
	}
	if err := decode(operation, output, &found); err != nil {
		return "", err
	}
	if !forge.ValidLogin(found.Login) {
		return "", &Error{Kind: ErrorMalformed, Operation: operation, Detail: "the answer names no account"}
	}
	return found.Login, nil
}

// The caller checks the login. The client's own token asks, because the lookup names no repository to
// get an installation token for.
func (c *Client) User(ctx context.Context, login string) (forge.Account, error) {
	return c.account(ctx, "", "users/"+url.PathEscape(login))
}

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

// With Unchanged, the rest is empty.
type Permission struct {
	Permission string
	Account    forge.Account
	ETag       string
	Unchanged  bool
}

// GitHub answers 404 for a login no one has. The caller checks the login.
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
	header, body, err := splitIncluded(operation, output)
	if err != nil {
		return Permission{}, err
	}
	// role_name may be a custom role's, which says nothing of what it allows.
	// permission is always one of GitHub's own four.
	var found struct {
		Permission string   `json:"permission"`
		User       *account `json:"user"`
	}
	if err := decode(operation, body, &found); err != nil {
		return Permission{}, err
	}
	return Permission{Permission: found.Permission, Account: found.User.neutral(), ETag: header.Get("ETag")}, nil
}

// A clone may take far longer than an API call, so only ctx, such as the step's
// own timeout, ends it.
func (c *Client) Clone(ctx context.Context, repository, directory string) error {
	if err := validRepository(repository); err != nil {
		return err
	}
	_, err := c.runUntil(ctx, repository, "clone repository", nil, "repo", "clone", repository, directory, "--", "--quiet")
	return err
}

type BranchPR struct {
	Number            int    `json:"number"`
	URL               string `json:"url"`
	State             string `json:"state"`
	HeadRefOid        string `json:"headRefOid"`
	HeadRefName       string `json:"headRefName"`
	IsCrossRepository bool   `json:"isCrossRepository"`
	Comments          []struct {
		Body        string `json:"body"`
		IsMinimized bool   `json:"isMinimized"`
	} `json:"comments"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

// BranchPR reads a pull request for a step. It is nil when the repository has
// no pull request with that number.
func (c *Client) BranchPR(ctx context.Context, repository string, number int) (*BranchPR, error) {
	var pr BranchPR
	if ok, err := c.viewPR(ctx, repository, number, "number,url,state,headRefOid,headRefName,isCrossRepository,comments,labels", &pr); !ok {
		return nil, err
	}
	return &pr, nil
}

// The body goes on stdin, so it never appears in a process list.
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

// GitHub answers 422 with the code already_exists, in the body gh prints, when
// the label exists. CreateLabel takes that as done.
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
