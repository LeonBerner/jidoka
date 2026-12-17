// Package fakeforgejo is a Forgejo server for tests: the part of Forgejo's
// REST API Jidoka uses, answering as Forgejo does, over state held in memory.
// A repository may be backed by a local Git remote, which its clone_url
// names, so pull requests read their head and base commits from what steps
// really pushed.
package fakeforgejo

import (
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Server is a fake Forgejo. Every request must carry Token, except one for a
// person's profile, which Forgejo shows to anyone unless SignInRequired is set.
type Server struct {
	*httptest.Server
	Token string
	// IgnoresHead makes the pull request list ignore its head filter, as
	// Forgejo v15 and older do.
	IgnoresHead bool
	// NoJobLogs makes the server answer as Forgejo v15 does, which has no
	// routes for a run's jobs or a job's log.
	NoJobLogs bool
	// MaxResponseItems, when positive, is the most items one page holds, as
	// Forgejo's MAX_RESPONSE_ITEMS setting is. A page holds 50 otherwise.
	// Set it through Update while requests may be running.
	MaxResponseItems int
	SignInRequired   bool

	mu    sync.Mutex
	user  User
	repos map[string]*Repo
	// accounts are logins by ID.
	accounts map[int64]string
	failures []failure
	calls    []string
	// comments numbers issue comments across every repository, as
	// Forgejo's comment IDs are.
	comments int64
}

type User struct {
	Login    string `json:"login"`
	Email    string `json:"email"`
	FullName string `json:"full_name"`
}

// Set a Repo's fields before requests reach it, or through Server.Update while
// they may.
type Repo struct {
	ID            int64
	Owner, Name   string
	DefaultBranch string
	// Remote is a local Git repository. When set, clone_url names it and
	// pull requests read their commits from it.
	Remote    string
	Protected bool
	// RequiredApprovals is how many approvals the default branch's rules want.
	RequiredApprovals int
	Admin             bool
	Private           bool
	// Collaborators are what accounts were given here, by ID: read, write or
	// admin.
	Collaborators map[int64]string
	// Teams are the teams of the organization that owns the repository. A nil
	// one means a person owns it.
	Teams []Team
	// MergeStyles are the merge styles the repository allows, such as "merge" and
	// "squash".
	MergeStyles []string
	Pulls       []*Pull
	Issues      map[int]*Issue
	Labels      []Label
	// Statuses are the commit statuses by commit SHA. The key "" holds the
	// statuses of every commit with none of its own.
	Statuses map[string][]Status
	// Runs are the repository's Forgejo Actions runs.
	Runs []Run
	// DeletedBranches are the branches deleted through the API, oldest
	// first. A repository with no Remote has every other branch.
	DeletedBranches []string
	// CannotAssign means the token's account may not change assignees, so
	// Forgejo ignores them in an edit without an error.
	CannotAssign bool
	next         int
}

type Pull struct {
	Number      int
	Title, Body string
	Head, Base  string
	// Fork means the head branch is in another repository.
	Fork                             bool
	Closed                           bool
	Merged                           bool
	MergeStyle, MergedHead, MergeSHA string
	// HeadSHA, BaseSHA and MergeBase stand in for a repository with no
	// Remote.
	HeadSHA, BaseSHA, MergeBase string
	Unmergeable                 bool
	// Conflicts makes a merge or a branch update fail with a conflict.
	Conflicts bool
	Updates   int
	Diff      string
	// Comments are what Jidoka posted on the pull request, and Discussion
	// what people wrote on it.
	Comments   []string
	Discussion []Comment
	Labels     []string
	Assignees  []string
	Reviews    []Review
	Commits    []Commit
	CreatedAt  time.Time
	UpdatedAt  time.Time
	ChangedAt  time.Time
}

// An Issue's number is its key in Repo.Issues.
type Issue struct {
	Title, Body string
	// Author is the login of who opened it. Empty stands for an account Forgejo
	// no longer has.
	Author   string
	Closed   bool
	Labels   []string
	Comments []Comment
	// Events are oldest first, as the issue's timeline shows them.
	Events    []LabelEvent
	UpdatedAt time.Time
	// Assignees are logins.
	Assignees []string
}

type Comment struct {
	ID        int64
	Login     string
	Body      string
	CreatedAt time.Time
}

// An empty Login stands for an account Forgejo no longer has.
type LabelEvent struct {
	Login   string
	Label   string
	Removed bool
	At      time.Time
}

type Label struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

type Status struct {
	Context   string `json:"context"`
	State     string `json:"status"`
	TargetURL string `json:"target_url"`
	// Description is a short fixed phrase on a Forgejo Actions job.
	Description string `json:"description"`
}

type failure struct {
	method, path string
	status       int
	message      string
	times        int
}

// New starts a fake Forgejo that the test closes when it ends.
func New(t testing.TB, token string, user User) *Server {
	t.Helper()
	s := &Server{Token: token, user: user, repos: map[string]*Repo{}, accounts: map[int64]string{UserID(user.Login): user.Login}}
	s.Server = httptest.NewServer(s.routes())
	t.Cleanup(s.Close)
	return s
}

func (s *Server) APIURL() string { return s.URL + "/api/v1" }

// AddRepo adds a repository with a main default branch that allows merge commits.
func (s *Server) AddRepo(owner, name string) *Repo {
	s.mu.Lock()
	defer s.mu.Unlock()
	repo := &Repo{
		ID:            int64(len(s.repos) + 1),
		Owner:         owner,
		Name:          name,
		DefaultBranch: "main",
		MergeStyles:   []string{"merge"},
		Issues:        map[int]*Issue{},
		Statuses:      map[string][]Status{},
	}
	s.repos[key(owner, name)] = repo
	return repo
}

// Update changes server state while requests may be running.
func (s *Server) Update(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

// Read reads server state while requests may be running.
func (s *Server) Read(read func()) { s.Update(read) }

// Fail answers the next times requests whose method is method and whose path,
// below the API root, starts with path, with status and a Forgejo error
// message. An empty message sends no body.
func (s *Server) Fail(method, path string, status int, message string, times int) {
	s.Update(func() {
		s.failures = append(s.failures, failure{method: method, path: path, status: status, message: message, times: times})
	})
}

// Calls are the requests made so far, as "METHOD /path?query" below the API
// root.
func (s *Server) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

func key(owner, name string) string { return strings.ToLower(owner + "/" + name) }

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, handler func(http.ResponseWriter, *http.Request, *Repo)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			repo, ok := s.repos[key(r.PathValue("owner"), r.PathValue("repo"))]
			if !ok {
				writeError(w, http.StatusNotFound, "The target couldn't be found.")
				return
			}
			handler(w, r, repo)
		})
	}
	mux.HandleFunc("GET /api/v1/user", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, s.user) })
	mux.HandleFunc("GET /api/v1/users/{username}", s.getAccount)
	mux.HandleFunc("GET /api/v1/users/search", s.searchAccounts)
	handle("GET /api/v1/repos/{owner}/{repo}", s.getRepo)
	mux.HandleFunc("GET /api/v1/teams/{id}/members", s.listTeamMembers)
	handle("GET /api/v1/repos/{owner}/{repo}/assignees", s.listAssignees)
	handle("GET /api/v1/repos/{owner}/{repo}/reviewers", s.listReviewers)
	handle("GET /api/v1/repos/{owner}/{repo}/teams", s.listTeams)
	handle("GET /api/v1/repos/{owner}/{repo}/branches/{branch...}", s.getBranch)
	handle("DELETE /api/v1/repos/{owner}/{repo}/branches/{branch...}", s.deleteBranch)
	handle("GET /api/v1/repos/{owner}/{repo}/pulls", s.listPulls)
	handle("POST /api/v1/repos/{owner}/{repo}/pulls", s.createPull)
	handle("GET /api/v1/repos/{owner}/{repo}/pulls/{index}", s.getPullOrDiff)
	handle("PATCH /api/v1/repos/{owner}/{repo}/pulls/{index}", withPull(s, s.editPull))
	handle("POST /api/v1/repos/{owner}/{repo}/pulls/{index}/merge", withPull(s, s.mergePull))
	handle("POST /api/v1/repos/{owner}/{repo}/pulls/{index}/update", withPull(s, s.updatePull))
	handle("GET /api/v1/repos/{owner}/{repo}/pulls/{index}/reviews", withPull(s, s.listReviews))
	handle("GET /api/v1/repos/{owner}/{repo}/pulls/{index}/reviews/{id}/comments", withPull(s, s.listReviewComments))
	handle("GET /api/v1/repos/{owner}/{repo}/pulls/{index}/commits", withPull(s, s.listCommits))
	handle("GET /api/v1/repos/{owner}/{repo}/commits/{ref}/status", s.combinedStatus)
	handle("GET /api/v1/repos/{owner}/{repo}/actions/runs", s.listRuns)
	handle("GET /api/v1/repos/{owner}/{repo}/actions/runs/{id}/jobs", s.listRunJobs)
	handle("GET /api/v1/repos/{owner}/{repo}/actions/jobs/{id}/logs", s.getJobLog)
	handle("GET /api/v1/repos/{owner}/{repo}/git/commits/{sha}", s.getCommit)
	handle("GET /api/v1/repos/{owner}/{repo}/compare/{basehead...}", s.compare)
	handle("GET /api/v1/repos/{owner}/{repo}/contents/{path...}", s.getContents)
	handle("GET /api/v1/repos/{owner}/{repo}/raw/{path...}", s.getRaw)
	handle("GET /api/v1/repos/{owner}/{repo}/issues", s.listIssues)
	handle("GET /api/v1/repos/{owner}/{repo}/issues/comments", s.listRepoComments)
	handle("GET /api/v1/repos/{owner}/{repo}/issues/{index}", s.getIssue)
	handle("PATCH /api/v1/repos/{owner}/{repo}/issues/{index}", s.editIssue)
	handle("GET /api/v1/repos/{owner}/{repo}/issues/{index}/timeline", s.timeline)
	handle("GET /api/v1/repos/{owner}/{repo}/issues/{index}/comments", s.listComments)
	handle("POST /api/v1/repos/{owner}/{repo}/issues/{index}/comments", s.createComment)
	handle("POST /api/v1/repos/{owner}/{repo}/issues/{index}/labels", s.addLabels)
	handle("DELETE /api/v1/repos/{owner}/{repo}/issues/{index}/labels/{identifier}", s.removeLabel)
	handle("GET /api/v1/repos/{owner}/{repo}/labels", s.listLabels)
	handle("POST /api/v1/repos/{owner}/{repo}/labels", s.createLabel)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		call := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1")
		if r.URL.RawQuery != "" {
			call += "?" + r.URL.RawQuery
		}
		s.calls = append(s.calls, call)
		profile := r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/users/") && r.Header.Get("Authorization") == "" && !s.SignInRequired
		if !profile && r.Header.Get("Authorization") != "token "+s.Token {
			writeError(w, http.StatusUnauthorized, "token is required")
			return
		}
		if s.failed(w, r) {
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) failed(w http.ResponseWriter, r *http.Request) bool {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	for index, fail := range s.failures {
		if fail.method != r.Method || !strings.HasPrefix(path, fail.path) {
			continue
		}
		if s.failures[index].times--; s.failures[index].times <= 0 {
			s.failures = slices.Delete(s.failures, index, index+1)
		}
		if fail.message == "" {
			w.WriteHeader(fail.status)
		} else {
			writeError(w, fail.status, fail.message)
		}
		return true
	}
	return false
}

func withPull(s *Server, handler func(http.ResponseWriter, *http.Request, *Repo, *Pull)) func(http.ResponseWriter, *http.Request, *Repo) {
	return func(w http.ResponseWriter, r *http.Request, repo *Repo) {
		number, _ := strconv.Atoi(r.PathValue("index"))
		for _, pull := range repo.Pulls {
			if pull.Number == number {
				handler(w, r, repo, pull)
				return
			}
		}
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
	}
}

func (s *Server) getPullOrDiff(w http.ResponseWriter, r *http.Request, repo *Repo) {
	index, isDiff := strings.CutSuffix(r.PathValue("index"), ".diff")
	if !isDiff {
		withPull(s, s.getPull)(w, r, repo)
		return
	}
	r.SetPathValue("index", index)
	withPull(s, func(w http.ResponseWriter, _ *http.Request, _ *Repo, pull *Pull) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, pull.Diff)
	})(w, r, repo)
}

func (s *Server) getRepo(w http.ResponseWriter, _ *http.Request, repo *Repo) {
	allows := func(style string) bool { return slices.Contains(repo.MergeStyles, style) }
	cloneURL := "https://forgejo.test/" + repo.Owner + "/" + repo.Name + ".git"
	if repo.Remote != "" {
		cloneURL = repo.Remote
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":                            repo.ID,
		"full_name":                     repo.Owner + "/" + repo.Name,
		"default_branch":                repo.DefaultBranch,
		"clone_url":                     cloneURL,
		"private":                       repo.Private,
		"permissions":                   map[string]bool{"admin": repo.Admin, "push": true, "pull": true},
		"allow_merge_commits":           allows("merge"),
		"allow_rebase":                  allows("rebase"),
		"allow_rebase_explicit":         allows("rebase-merge"),
		"allow_squash_merge":            allows("squash"),
		"allow_fast_forward_only_merge": allows("fast-forward-only"),
		"default_merge_style":           "merge",
	})
}

// listPulls filters by state and, like Forgejo after v15, by head branch. It
// pages by page and limit, newest first.
func (s *Server) listPulls(w http.ResponseWriter, r *http.Request, repo *Repo) {
	query := r.URL.Query()
	var found []map[string]any
	for _, pull := range slices.Backward(repo.Pulls) {
		open := !pull.Closed && !pull.Merged
		switch state := query.Get("state"); {
		case state == "closed" && open, (state == "" || state == "open") && !open:
			continue
		}
		if head := query.Get("head"); head != "" && head != pull.Head && !s.IgnoresHead {
			continue
		}
		found = append(found, repo.pullJSON(pull))
	}
	writePage(w, r, s.pageSize(), found)
}

func (s *Server) createPull(w http.ResponseWriter, r *http.Request, repo *Repo) {
	var request struct{ Head, Base, Title, Body string }
	if !readJSON(w, r, &request) {
		return
	}
	if request.Base == "" {
		request.Base = repo.DefaultBranch
	}
	for _, pull := range repo.Pulls {
		if pull.Head == request.Head && pull.Base == request.Base && !pull.Closed && !pull.Merged {
			writeError(w, http.StatusConflict, fmt.Sprintf("pull request already exists for these targets [id: %d]", pull.Number))
			return
		}
	}
	if repo.Remote != "" && repo.revParse(request.Head) == "" {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	pull := repo.addPull(request.Head, request.Base)
	pull.Title, pull.Body = request.Title, request.Body
	writeJSON(w, http.StatusCreated, repo.pullJSON(pull))
}

func (s *Server) getPull(w http.ResponseWriter, _ *http.Request, repo *Repo, pull *Pull) {
	writeJSON(w, http.StatusOK, repo.pullJSON(pull))
}

func (s *Server) editPull(w http.ResponseWriter, r *http.Request, repo *Repo, pull *Pull) {
	var request struct {
		Title, Body, State *string
		Base               string
	}
	if !readJSON(w, r, &request) {
		return
	}
	if request.State != nil {
		if pull.Merged {
			writeError(w, http.StatusPreconditionFailed, "cannot change state of this pull request, it was already merged")
			return
		}
		if closed := *request.State == "closed"; closed != pull.Closed {
			pull.Closed, pull.ChangedAt = closed, time.Now().UTC()
		}
	}
	if request.Title != nil {
		pull.Title = *request.Title
	}
	if request.Body != nil {
		pull.Body = *request.Body
	}
	if request.Base != "" {
		pull.Base = request.Base
	}
	writeJSON(w, http.StatusCreated, repo.pullJSON(pull))
}

func (s *Server) mergePull(w http.ResponseWriter, r *http.Request, repo *Repo, pull *Pull) {
	var request struct {
		Do                     string
		HeadCommitID           string `json:"head_commit_id"`
		DeleteBranchAfterMerge bool   `json:"delete_branch_after_merge"`
	}
	if !readJSON(w, r, &request) {
		return
	}
	switch {
	case pull.Merged:
		writeError(w, http.StatusMethodNotAllowed, "")
	case pull.Closed:
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
	case pull.Unmergeable:
		writeError(w, http.StatusMethodNotAllowed, "Please try again later")
	case !slices.Contains(repo.MergeStyles, request.Do):
		writeError(w, http.StatusMethodNotAllowed, request.Do+" is not an allowed merge style for this repository")
	case pull.Conflicts:
		// Forgejo sends the conflict error itself, which has no message.
		writeJSON(w, http.StatusConflict, map[string]any{"Style": request.Do, "StdOut": "", "StdErr": "CONFLICT (content)", "Err": map[string]any{}})
	case request.HeadCommitID != "" && request.HeadCommitID != repo.headSHA(pull):
		writeError(w, http.StatusConflict, "head out of date")
	default:
		pull.MergedHead, pull.MergeStyle = repo.headSHA(pull), request.Do
		pull.Merged, pull.MergeSHA, pull.ChangedAt = true, "merge-"+pull.MergedHead, time.Now().UTC()
		if !request.DeleteBranchAfterMerge {
			writeError(w, http.StatusInternalServerError, "the fake only merges when asked to delete the branch")
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

func (s *Server) getCommit(w http.ResponseWriter, r *http.Request, repo *Repo) {
	commits := strings.Fields(repo.git("rev-list", "--parents", "-n", "1", "--end-of-options", r.PathValue("sha")))
	if len(commits) == 0 {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	parents := []map[string]string{}
	for _, parent := range commits[1:] {
		parents = append(parents, map[string]string{"sha": parent})
	}
	writeJSON(w, http.StatusOK, map[string]any{"sha": commits[0], "parents": parents})
}

// compare counts the commits the head of base...head has that the base
// lacks, in the repository's Remote, as Forgejo's total_commits does. The
// base is a branch or a commit.
func (s *Server) compare(w http.ResponseWriter, r *http.Request, repo *Repo) {
	base, head, _ := strings.Cut(r.PathValue("basehead"), "...")
	if branch := repo.revParse(base); branch != "" {
		base = branch
	}
	total, err := strconv.Atoi(repo.git("rev-list", "--count", "--end-of-options", base+".."+head))
	if err != nil {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"total_commits": total})
}

func (s *Server) updatePull(w http.ResponseWriter, _ *http.Request, _ *Repo, pull *Pull) {
	if pull.Conflicts {
		writeError(w, http.StatusConflict, "merge failed because of conflict")
		return
	}
	pull.Updates++
	pull.MergeBase = pull.BaseSHA
	w.WriteHeader(http.StatusOK)
}

func (s *Server) combinedStatus(w http.ResponseWriter, r *http.Request, repo *Repo) {
	statuses, ok := repo.Statuses[r.PathValue("ref")]
	if !ok {
		statuses = repo.Statuses[""]
	}
	writeJSON(w, http.StatusOK, map[string]any{"sha": r.PathValue("ref"), "total_count": len(statuses), "statuses": nonNil(statuses)})
}

func (s *Server) getIssue(w http.ResponseWriter, r *http.Request, repo *Repo) {
	number, _ := strconv.Atoi(r.PathValue("index"))
	if issue, ok := repo.Issues[number]; ok {
		writeJSON(w, http.StatusOK, repo.issueJSON(number, issue))
		return
	}
	for _, pull := range repo.Pulls {
		if pull.Number == number {
			writeJSON(w, http.StatusOK, map[string]any{"number": number, "title": pull.Title, "body": pull.Body, "labels": repo.labelsJSON(pull.Labels), "assignees": accounts(pull.Assignees), "pull_request": map[string]any{"merged": pull.Merged}})
			return
		}
	}
	writeError(w, http.StatusNotFound, "The target couldn't be found.")
}

// listIssues lists issues, never pull requests, as Forgejo does when asked
// for type=issues. It filters by state, by labels that must all be on the
// issue, and by since, the time an issue was last updated. It pages by page
// and limit, newest first.
func (s *Server) listIssues(w http.ResponseWriter, r *http.Request, repo *Repo) {
	query := r.URL.Query()
	if query.Get("type") != "issues" {
		writeError(w, http.StatusUnprocessableEntity, "the fake lists only type=issues")
		return
	}
	var since time.Time
	if text := query.Get("since"); text != "" {
		parsed, err := time.Parse(time.RFC3339, text)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		since = parsed
	}
	var labels []string
	if text := query.Get("labels"); text != "" {
		labels = strings.Split(text, ",")
	}
	numbers := slices.Sorted(maps.Keys(repo.Issues))
	var found []map[string]any
	for _, number := range slices.Backward(numbers) {
		issue := repo.Issues[number]
		switch state := query.Get("state"); {
		case state == "closed" && !issue.Closed, (state == "" || state == "open") && issue.Closed:
			continue
		}
		if issue.UpdatedAt.Before(since) {
			continue
		}
		if !slices.ContainsFunc(labels, func(want string) bool { return !slices.Contains(issue.Labels, want) }) {
			found = append(found, repo.issueJSON(number, issue))
		}
	}
	writePage(w, r, s.pageSize(), found)
}

func (s *Server) editIssue(w http.ResponseWriter, r *http.Request, repo *Repo) {
	var request struct {
		State string
		// Assignees replace the issue's, as in Forgejo.
		Assignees *[]string
	}
	if !readJSON(w, r, &request) {
		return
	}
	number, _ := strconv.Atoi(r.PathValue("index"))
	issue, ok := repo.Issues[number]
	if pull := repo.pull(r.PathValue("index")); !ok && pull != nil {
		if request.Assignees != nil && !repo.CannotAssign {
			pull.Assignees = slices.Clone(*request.Assignees)
		}
		writeJSON(w, http.StatusCreated, map[string]any{"number": number, "assignees": accounts(pull.Assignees)})
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	if request.Assignees != nil && !repo.CannotAssign {
		issue.Assignees = slices.Clone(*request.Assignees)
	}
	switch request.State {
	case "open", "closed":
		issue.Closed = request.State == "closed"
		issue.UpdatedAt = time.Now().UTC()
	case "":
	default:
		writeError(w, http.StatusUnprocessableEntity, "state: invalid "+request.State)
		return
	}
	writeJSON(w, http.StatusCreated, repo.issueJSON(number, issue))
}

// As in Forgejo's timeline, a "label" entry's body is "1" when the label went on
// and empty when it came off.
// came off.
func (s *Server) timeline(w http.ResponseWriter, r *http.Request, repo *Repo) {
	number, _ := strconv.Atoi(r.PathValue("index"))
	issue, ok := repo.Issues[number]
	if !ok {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	events := []map[string]any{}
	for _, event := range issue.Events {
		body := "1"
		if event.Removed {
			body = ""
		}
		var user any
		if event.Login != "" {
			user = account(event.Login)
		}
		var label any
		for _, known := range repo.Labels {
			if known.Name == event.Label {
				label = known
			}
		}
		events = append(events, map[string]any{"type": "label", "body": body, "user": user, "label": label, "created_at": event.At})
	}
	writePage(w, r, s.pageSize(), events)
}

func (s *Server) listComments(w http.ResponseWriter, r *http.Request, repo *Repo) {
	number, _ := strconv.Atoi(r.PathValue("index"))
	if issue, ok := repo.Issues[number]; ok {
		found := []map[string]any{}
		for _, comment := range issue.Comments {
			found = append(found, repo.commentJSON(number, comment))
		}
		writeJSON(w, http.StatusOK, found)
		return
	}
	pull := repo.pull(r.PathValue("index"))
	if pull == nil {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	found := []map[string]any{}
	for index, body := range pull.Comments {
		found = append(found, map[string]any{"id": index + 1, "body": body, "user": account(s.user.Login)})
	}
	for _, comment := range pull.Discussion {
		found = append(found, repo.commentJSON(pull.Number, comment))
	}
	writeJSON(w, http.StatusOK, found)
}

// As Forgejo does, listRepoComments gives comments oldest first.
func (s *Server) listRepoComments(w http.ResponseWriter, r *http.Request, repo *Repo) {
	var since time.Time
	if text := r.URL.Query().Get("since"); text != "" {
		parsed, err := time.Parse(time.RFC3339, text)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		since = parsed
	}
	type numbered struct {
		number  int
		comment Comment
	}
	var all []numbered
	for number, issue := range repo.Issues {
		for _, comment := range issue.Comments {
			if !comment.CreatedAt.Before(since) {
				all = append(all, numbered{number, comment})
			}
		}
	}
	slices.SortFunc(all, func(a, b numbered) int {
		if c := a.comment.CreatedAt.Compare(b.comment.CreatedAt); c != 0 {
			return c
		}
		return int(a.comment.ID - b.comment.ID)
	})
	found := make([]map[string]any, len(all))
	for index, each := range all {
		found[index] = repo.commentJSON(each.number, each.comment)
	}
	writePage(w, r, s.pageSize(), found)
}

func (s *Server) createComment(w http.ResponseWriter, r *http.Request, repo *Repo) {
	var request struct{ Body string }
	if !readJSON(w, r, &request) {
		return
	}
	number, _ := strconv.Atoi(r.PathValue("index"))
	if issue, ok := repo.Issues[number]; ok {
		s.comments++
		comment := Comment{ID: s.comments, Login: s.user.Login, Body: request.Body, CreatedAt: time.Now().UTC()}
		issue.Comments = append(issue.Comments, comment)
		issue.UpdatedAt = comment.CreatedAt
		writeJSON(w, http.StatusCreated, repo.commentJSON(number, comment))
		return
	}
	pull := repo.pull(r.PathValue("index"))
	if pull == nil {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	pull.Comments = append(pull.Comments, request.Body)
	writeJSON(w, http.StatusCreated, map[string]any{"id": len(pull.Comments), "body": request.Body})
}

// AddIssue numbers the issue after every pull request and issue so far, and
// returns its number.
func (s *Server) AddIssue(repo *Repo, issue *Issue) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	repo.next++
	for repo.Issues[repo.next] != nil {
		repo.next++
	}
	if issue.UpdatedAt.IsZero() {
		issue.UpdatedAt = time.Now().UTC()
	}
	repo.Issues[repo.next] = issue
	return repo.next
}

// UserID is the ID of the account with login, as Forgejo gives it in a user's
// "id". Logins match in any case.
func UserID(login string) int64 {
	return int64(crc32.ChecksumIEEE([]byte(strings.ToLower(login)))) + 1
}

// account is the user Forgejo shows for login. An empty one stands for an
// account that is gone, and forgejo-actions is Forgejo's own.
func account(login string) map[string]any {
	switch login {
	case "":
		return map[string]any{"login": "Ghost", "id": -1}
	case "forgejo-actions":
		return map[string]any{"login": login, "id": -2}
	}
	return map[string]any{"login": login, "id": UserID(login)}
}

func accounts(logins []string) []map[string]any {
	found := []map[string]any{}
	for _, login := range logins {
		found = append(found, account(login))
	}
	return found
}

func (s *Server) Comment(issue *Issue, login, body string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.comments++
	issue.Comments = append(issue.Comments, Comment{ID: s.comments, Login: login, Body: body, CreatedAt: at})
	issue.UpdatedAt = at
}

func (s *Server) AddPull(repo *Repo, head, base string) *Pull {
	s.mu.Lock()
	defer s.mu.Unlock()
	return repo.addPull(head, base)
}

func (repo *Repo) addPull(head, base string) *Pull {
	repo.next++
	for repo.Issues[repo.next] != nil {
		repo.next++
	}
	pull := &Pull{Number: repo.next, Head: head, Base: base, CreatedAt: time.Now().UTC()}
	repo.Pulls = append(repo.Pulls, pull)
	return pull
}

func (repo *Repo) pull(index string) *Pull {
	number, _ := strconv.Atoi(index)
	for _, pull := range repo.Pulls {
		if pull.Number == number {
			return pull
		}
	}
	return nil
}

// labelsOn is the labels on an issue or pull request, and the issue when it
// is one. Both are nil when there is neither.
func (repo *Repo) labelsOn(index string) (*[]string, *Issue) {
	if pull := repo.pull(index); pull != nil {
		return &pull.Labels, nil
	}
	number, _ := strconv.Atoi(index)
	if issue, ok := repo.Issues[number]; ok {
		return &issue.Labels, issue
	}
	return nil, nil
}

func (repo *Repo) htmlURL(kind string, number int) string {
	return "https://forgejo.test/" + repo.Owner + "/" + repo.Name + "/" + kind + "/" + strconv.Itoa(number)
}

func (repo *Repo) issueJSON(number int, issue *Issue) map[string]any {
	state := "open"
	if issue.Closed {
		state = "closed"
	}
	return map[string]any{
		"number":     number,
		"title":      issue.Title,
		"body":       issue.Body,
		"state":      state,
		"html_url":   repo.htmlURL("issues", number),
		"labels":     repo.labelsJSON(issue.Labels),
		"updated_at": issue.UpdatedAt,
		"user":       account(issue.Author),
		"assignees":  accounts(issue.Assignees),
	}
}

func (repo *Repo) commentJSON(number int, comment Comment) map[string]any {
	return map[string]any{
		"id":         comment.ID,
		"body":       comment.Body,
		"user":       account(comment.Login),
		"issue_url":  repo.htmlURL("issues", number),
		"html_url":   repo.htmlURL("issues", number) + "#issuecomment-" + strconv.FormatInt(comment.ID, 10),
		"created_at": comment.CreatedAt,
		"updated_at": comment.CreatedAt,
	}
}

func (repo *Repo) pullJSON(pull *Pull) map[string]any {
	state := "open"
	if pull.Closed || pull.Merged {
		state = "closed"
	}
	headRepo := repo.ID
	if pull.Fork {
		headRepo = repo.ID + 1000
	}
	body := map[string]any{
		"number":     pull.Number,
		"title":      pull.Title,
		"body":       pull.Body,
		"state":      state,
		"html_url":   repo.htmlURL("pulls", pull.Number),
		"mergeable":  !pull.Unmergeable,
		"merged":     pull.Merged,
		"merge_base": repo.mergeBase(pull),
		"head":       map[string]any{"ref": pull.Head, "sha": repo.headSHA(pull), "repo_id": headRepo},
		"base":       map[string]any{"ref": pull.Base, "sha": repo.baseSHA(pull), "repo_id": repo.ID},
		"labels":     repo.labelsJSON(pull.Labels),
		"created_at": pull.CreatedAt,
		"updated_at": pull.UpdatedAt,
	}
	if pull.Merged {
		body["merge_commit_sha"], body["merged_at"], body["closed_at"] = pull.MergeSHA, pull.ChangedAt, pull.ChangedAt
	} else if pull.Closed {
		body["closed_at"] = pull.ChangedAt
	}
	return body
}

func (repo *Repo) labelsJSON(names []string) []Label {
	labels := []Label{}
	for _, name := range names {
		for _, label := range repo.Labels {
			if label.Name == name {
				labels = append(labels, label)
				break
			}
		}
	}
	return labels
}

func (repo *Repo) headSHA(pull *Pull) string {
	if pull.Merged {
		return pull.MergedHead
	}
	if repo.Remote == "" {
		return pull.HeadSHA
	}
	return repo.revParse(pull.Head)
}

func (repo *Repo) baseSHA(pull *Pull) string {
	if repo.Remote == "" {
		return pull.BaseSHA
	}
	return repo.revParse(pull.Base)
}

func (repo *Repo) mergeBase(pull *Pull) string {
	if repo.Remote == "" {
		return pull.MergeBase
	}
	return repo.git("merge-base", "refs/heads/"+pull.Head, "refs/heads/"+pull.Base)
}

func (repo *Repo) revParse(branch string) string {
	if repo.Remote == "" {
		return ""
	}
	return repo.git("rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
}

func (repo *Repo) git(args ...string) string {
	output, err := repo.gitBytes(args...)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

// gitBytes keeps what git prints byte for byte, such as a file's contents.
func (repo *Repo) gitBytes(args ...string) ([]byte, error) {
	return exec.Command("git", append([]string{"--git-dir", repo.Remote}, args...)...).Output()
}

func nonNil[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

func (s *Server) pageSize() int {
	if s.MaxResponseItems > 0 {
		return s.MaxResponseItems
	}
	return 50
}

func writePage[T any](w http.ResponseWriter, r *http.Request, size int, items []T) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	page, limit = max(page, 1), min(max(limit, 1), size)
	start := min((page-1)*limit, len(items))
	writeJSON(w, http.StatusOK, nonNil(items[start:min(start+limit, len(items))]))
}

func readJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	if err := json.NewDecoder(r.Body).Decode(target); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// writeError answers as Forgejo's APIContext.Error does.
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"message": message, "url": "https://forgejo.test/api/swagger"})
}
