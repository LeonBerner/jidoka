package fakeforgejo

import (
	"net/http"
	"strconv"
	"time"
)

// A Review's ID is its place in the pull request's reviews, from 1.
type Review struct {
	Login    string
	State    string
	Body     string
	Comments []LineComment
	// SubmittedAt is when the review was started, as on Forgejo, and UpdatedAt
	// when it was submitted. They are one time unless UpdatedAt is set.
	SubmittedAt, UpdatedAt time.Time
	Dismissed              bool
	// Unofficial means the review does not count towards the base branch's
	// rules, such as one by a person who may not write.
	Unofficial bool
	Stale      bool
}

// LineComment is a review's comment on a line of the diff, or on one that was
// removed when OldLine is set. Login is who wrote it, the review's author
// unless set: Forgejo keeps replies in the review they answer.
type LineComment struct {
	Login     string
	Path      string
	Line      int
	OldLine   int
	Body      string
	CreatedAt time.Time
}

// An empty Login stands for an author no Forgejo account matches.
type Commit struct {
	SHA       string
	Login     string
	Message   string
	Committed time.Time
}

func (s *Server) listReviews(w http.ResponseWriter, r *http.Request, repo *Repo, pull *Pull) {
	reviews := []map[string]any{}
	for index, review := range pull.Reviews {
		updated := review.UpdatedAt
		if updated.IsZero() {
			updated = review.SubmittedAt
		}
		reviews = append(reviews, map[string]any{
			"id":             index + 1,
			"user":           account(review.Login),
			"state":          review.State,
			"body":           review.Body,
			"html_url":       repo.htmlURL("pulls", pull.Number) + "#issuecomment-r" + strconv.Itoa(index+1),
			"comments_count": len(review.Comments),
			"submitted_at":   review.SubmittedAt,
			"updated_at":     updated,
			"dismissed":      review.Dismissed,
			"official":       !review.Unofficial,
			"stale":          review.Stale,
		})
	}
	writePage(w, r, s.pageSize(), reviews)
}

// Forgejo lists a review's comments all at once, without pages.
func (s *Server) listReviewComments(w http.ResponseWriter, r *http.Request, repo *Repo, pull *Pull) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	if id < 1 || id > len(pull.Reviews) {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	review := pull.Reviews[id-1]
	comments := []map[string]any{}
	for index, comment := range review.Comments {
		login := comment.Login
		if login == "" {
			login = review.Login
		}
		comments = append(comments, map[string]any{
			"id":                id*1000 + index,
			"user":              account(login),
			"body":              comment.Body,
			"path":              comment.Path,
			"position":          comment.Line,
			"original_position": comment.OldLine,
			"html_url":          repo.htmlURL("pulls", pull.Number) + "/files#issuecomment-" + strconv.Itoa(id*1000+index),
			"created_at":        comment.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, comments)
}

func (s *Server) listCommits(w http.ResponseWriter, r *http.Request, repo *Repo, pull *Pull) {
	commits := []map[string]any{}
	for _, commit := range pull.Commits {
		found := map[string]any{
			"sha":      commit.SHA,
			"html_url": "https://forgejo.test/" + repo.Owner + "/" + repo.Name + "/commit/" + commit.SHA,
			"commit": map[string]any{
				"message":   commit.Message,
				"committer": map[string]any{"date": commit.Committed},
			},
			"author": nil,
		}
		if commit.Login != "" {
			found["author"] = account(commit.Login)
		}
		commits = append(commits, found)
	}
	writePage(w, r, s.pageSize(), commits)
}
