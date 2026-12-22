package fakeforgejo

import (
	"net/http"
	"strconv"
	"time"
)

type Review struct {
	// ID is the place of the review in Pull.Reviews, from 1, unless set.
	ID       int
	Login    string
	State    string
	Body     string
	Comments []LineComment
	// SubmittedAt is when the review was started, as on Forgejo, and UpdatedAt
	// when it was submitted. They are one time unless UpdatedAt is set.
	SubmittedAt, UpdatedAt time.Time
	Dismissed              bool
	Unofficial             bool
	Stale                  bool
}

// Login is the review's author unless set: Forgejo keeps replies in the review
// they answer.
type LineComment struct {
	Login     string
	Path      string
	Line      int
	OldLine   int
	Body      string
	CreatedAt time.Time
}

type Commit struct {
	SHA       string
	Login     string
	Message   string
	Committed time.Time
}

func (p *Pull) reviewID(index int) int {
	if id := p.Reviews[index].ID; id != 0 {
		return id
	}
	return index + 1
}

func (s *Server) listReviews(w http.ResponseWriter, r *http.Request, repo *Repo, pull *Pull) {
	reviews := []map[string]any{}
	for index, review := range pull.Reviews {
		updated := review.UpdatedAt
		if updated.IsZero() {
			updated = review.SubmittedAt
		}
		reviews = append(reviews, map[string]any{
			"id":             pull.reviewID(index),
			"user":           account(review.Login),
			"state":          review.State,
			"body":           review.Body,
			"html_url":       repo.htmlURL("pulls", pull.Number) + "#issuecomment-r" + strconv.Itoa(pull.reviewID(index)),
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
	at := 0
	for at < len(pull.Reviews) && pull.reviewID(at) != id {
		at++
	}
	if at == len(pull.Reviews) {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	review := pull.Reviews[at]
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
	if len(pull.Commits) == 0 && pull.MergeBase != "" && pull.HeadSHA != "" {
		writePage(w, r, s.pageSize(), repo.commits("--reverse", pull.MergeBase+".."+pull.HeadSHA))
		return
	}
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
