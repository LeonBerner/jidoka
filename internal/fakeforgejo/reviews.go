package fakeforgejo

import (
	"net/http"
	"strconv"
	"time"
)

// Review is one review of a pull request, with its comments on the diff.
// Its ID is its place in the pull request's reviews, from 1.
type Review struct {
	Login       string
	State       string
	Body        string
	Comments    []LineComment
	SubmittedAt time.Time
}

// LineComment is a review's comment on a line of the diff.
type LineComment struct {
	Path      string
	Body      string
	CreatedAt time.Time
}

// Commit is one commit of a pull request. An empty Login stands for an
// author no Forgejo account matches.
type Commit struct {
	SHA       string
	Login     string
	Message   string
	Committed time.Time
}

func (s *Server) listReviews(w http.ResponseWriter, r *http.Request, repo *Repo, pull *Pull) {
	reviews := []map[string]any{}
	for index, review := range pull.Reviews {
		reviews = append(reviews, map[string]any{
			"id":             index + 1,
			"user":           account(review.Login),
			"state":          review.State,
			"body":           review.Body,
			"html_url":       repo.htmlURL("pulls", pull.Number) + "#issuecomment-r" + strconv.Itoa(index+1),
			"comments_count": len(review.Comments),
			"submitted_at":   review.SubmittedAt,
		})
	}
	writePage(w, r, s.pageSize(), reviews)
}

// listReviewComments lists a review's comments on the diff, all at once, as
// Forgejo does.
func (s *Server) listReviewComments(w http.ResponseWriter, r *http.Request, repo *Repo, pull *Pull) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	if id < 1 || id > len(pull.Reviews) {
		writeError(w, http.StatusNotFound, "The target couldn't be found.")
		return
	}
	review := pull.Reviews[id-1]
	comments := []map[string]any{}
	for index, comment := range review.Comments {
		comments = append(comments, map[string]any{
			"id":         id*1000 + index,
			"user":       account(review.Login),
			"body":       comment.Body,
			"path":       comment.Path,
			"html_url":   repo.htmlURL("pulls", pull.Number) + "/files#issuecomment-" + strconv.Itoa(id*1000+index),
			"created_at": comment.CreatedAt,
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
