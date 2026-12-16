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

// changeSettle is how old a pull request's last change must be before a read of
// its comments stands. A forge tells times to the second, so a change in the
// second of the last one would not show.
const changeSettle = time.Minute

// commentReads remembers the pull requests whose comments were read and asked
// for nothing, so they are not read again until something on them changes. A
// process that starts reads each once.
type commentReads struct {
	mu   sync.Mutex
	read map[string]commentRead
}

// commentRead is a pull request and its job as they were when its comments
// were read.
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

// actOnComments reads what people and review bots wrote on a job's open pull
// request since the job last acted on any, and does what they ask. It returns
// true when this look is over: the job moved, or comments ask for something
// that waits, so the pull request must not merge now. So must an error.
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
	event := e.commentsEvent(job, repo.Host, batch)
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

// unread is the comments posted since the job last acted on any, with whom
// each counts as. It asks once for each account, and once more for one that
// gives commands, and leaves review bots out when bots is false.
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

// commentsEvent is what batch, on the forge at host, makes happen to job.
func (e *Engine) commentsEvent(job jobstore.Job, host string, batch ship.Batch) jobs.PRComments {
	quoted := batch.Quote()
	event := jobs.PRComments{Through: batch.Through, Act: jobs.PRAct(batch.Act), By: batch.By, Bot: batch.Bot, Findings: quoted.Findings}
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
	if url := e.jobURL(job.ID); url != "" {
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
