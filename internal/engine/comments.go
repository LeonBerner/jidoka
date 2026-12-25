package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// A forge tells times to the second, so a change in the same second as the last
// one would not show before changeSettle.
const changeSettle = time.Minute

type commentReads struct {
	mu   sync.Mutex
	read map[string]commentRead
}

type commentRead struct {
	updated time.Time
	state   jobs.State
	turn    time.Time
}

func readOf(job jobstore.Job, pr forge.PR) commentRead {
	read := commentRead{updated: pr.UpdatedAt.UTC(), state: job.State}
	if job.PRStateAt != nil {
		read.turn = job.PRStateAt.UTC()
	}
	return read
}

func (c *commentReads) stands(jobID string, read commentRead) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !read.updated.IsZero() && c.read[jobID] == read
}

func (c *commentReads) keep(jobID string, read commentRead) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.read == nil {
		c.read = map[string]commentRead{}
	}
	c.read[jobID] = read
}

func (c *commentReads) forget(jobID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.read, jobID)
}

// When actOnComments returns true or an error, the pull request must not merge
// in this look.
func (e *Engine) actOnComments(ctx context.Context, job jobstore.Job, pr forge.PR) (bool, error) {
	if e.Writer == nil || job.Eval {
		return false, nil
	}
	read := readOf(job, pr)
	if e.comments.stands(job.ID, read) {
		return false, nil
	}
	host, repo, err := e.forges().Resolve(job.Repo)
	if err != nil {
		return false, err
	}
	written, err := host.ReviewComments(ctx, repo, pr.Number)
	if err != nil {
		return false, fmt.Errorf("read the comments: %w", err)
	}
	policy := e.retryPolicies(e.currentFactory(), job.Agent)[jobs.ReviewRequested]
	comments, err := e.unread(ctx, job, repo, written, policy.Retries > 0)
	if err != nil {
		return false, err
	}
	batch := ship.ReadComments(comments, job.State == jobs.PRReady, e.now())
	if batch.Wait {
		return true, nil
	}
	if batch.Act == "" {
		if e.now().Sub(pr.UpdatedAt) > changeSettle {
			e.comments.keep(job.ID, read)
		}
		return false, nil
	}
	event := e.commentBatch(job, repo.Host, batch)
	event.Retry = policy
	_, moved, err := e.Store.ActOnPRComments(ctx, job, event)
	if errors.Is(err, jobs.ErrStillWorking) || errors.Is(err, jobs.ErrIssueTaken) {
		fmt.Fprintf(e.Log, "jidoka: job %s: pull request #%d: comments wait: %v\n", job.ID, pr.Number, err)
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if moved {
		fmt.Fprintf(e.Log, "jidoka: job %s: pull request #%d: %s asked to %s\n", job.ID, pr.Number, batch.By, batch.Act)
	}
	return true, nil
}

func (e *Engine) unread(ctx context.Context, job jobstore.Job, repo forge.RepoRef, written []forge.ReviewComment, bots bool) ([]ship.Comment, error) {
	type asker struct {
		forge.Account
		commands bool
	}
	writers := map[asker]ship.Writer{}
	var comments []ship.Comment
	for _, each := range written {
		if job.PRReadThrough != nil && !each.PostedAt.After(*job.PRReadThrough) || forge.Marked(each.Body) {
			continue
		}
		_, commands := ship.Command(each.Body)
		from := asker{each.Account, commands}
		writer, known := writers[from]
		if !known {
			var err error
			if writer, err = e.Writer(ctx, repo, each.Account, job.ID, commands); err != nil {
				return nil, fmt.Errorf("may %s give Jidoka work: %w", each.Account.Login, err)
			}
			writers[from] = writer
		}
		if writer.Bot && !bots {
			continue
		}
		comments = append(comments, ship.Comment{ReviewComment: each, Writer: writer})
	}
	return comments, nil
}

func (e *Engine) commentBatch(job jobstore.Job, host string, batch ship.Batch) jobs.CommentBatch {
	quoted := batch.Quote()
	event := jobs.CommentBatch{Through: batch.Through, Act: jobs.PRAct(batch.Act), By: batch.By, Bot: batch.Bot, Findings: quoted.Findings}
	if batch.User != "" {
		event.ActsFor = jobs.ActsForUser(batch.User)
	}
	for i, each := range quoted.People {
		if i == 0 && quoted.Omitted > 0 {
			each.Body = fmt.Sprintf("%d older comments are left out here. Read them on the pull request.\n\n%s", quoted.Omitted, each.Body)
		}
		event.Notes = append(event.Notes, jobs.Note{By: each.By, Comment: jobs.Comment{Body: each.Body, Key: jobs.PRCommentKey(host, each.ID)}})
	}
	link := "its job"
	if url := e.JobURL(job.ID); url != "" {
		link = "[its job](" + url + ")"
	}
	switch batch.Act {
	case ship.ActStop:
		event.Answer = fmt.Sprintf("Stopped %s.", link)
	case ship.ActRetry:
		event.Answer = fmt.Sprintf("Running %s again.", link)
	default:
		var from []string
		for _, each := range batch.Comments {
			if login := each.Account.Login; !slices.Contains(from, login) {
				from = append(from, login)
			}
		}
		count := fmt.Sprintf("%d comments", len(batch.Comments))
		if len(batch.Comments) == 1 {
			count = "1 comment"
		}
		event.Answer = fmt.Sprintf("Working on %s from %s in %s.", count, strings.Join(from, ", "), link)
	}
	return event
}
