package lessons

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

const maxQuote = 2000

type JobFacts struct {
	JobID    string
	Repo     string
	PRURL    string
	MergedAt time.Time
	Replies  []Note
	// Runs are oldest first, without the merge gate runs.
	Runs        []Run
	StewardRuns int
}

type Note struct {
	Author string
	Body   string
	At     time.Time
}

type Run struct {
	QueuedAt time.Time
	Failed   string
}

// Corrections asks mayStart only about comments, because only someone who may
// start jobs can reply to one.
func Corrections(job JobFacts, comments []forge.ReviewComment, commits []forge.Commit, mayStart func(login string) bool) []Evidence {
	followed := func(at time.Time) bool {
		changed := func(then time.Time) bool { return then.After(at) && !then.After(job.MergedAt) }
		for _, commit := range commits {
			if changed(commit.At) {
				return true
			}
		}
		for _, run := range job.Runs {
			if changed(run.QueuedAt) {
				return true
			}
		}
		return false
	}
	person := func(login string, bot bool) bool { return login != "" && !bot && mayStart(login) }
	var found []Evidence
	add := func(kind Kind, source, author, url, text string, at time.Time) {
		found = append(found, Evidence{
			ID:     evidenceID(job.JobID, kind, source),
			JobID:  job.JobID,
			Repo:   job.Repo,
			PRURL:  job.PRURL,
			URL:    url,
			Author: author,
			At:     at,
			Kind:   kind,
			Quote:  runnerv1.Quote(text, maxQuote),
		})
	}
	for _, comment := range comments {
		if !person(comment.Account.Login, comment.Account.Bot) || comment.At.After(job.MergedAt) || !followed(comment.At) {
			continue
		}
		text := comment.Body
		if comment.Path != "" {
			text = comment.Path + ": " + text
		}
		add(Comment, comment.URL, comment.Account.Login, comment.URL, text, comment.At)
	}
	for _, reply := range job.Replies {
		if followed(reply.At) {
			add(Reply, reply.Author+" "+reply.At.UTC().Format(time.RFC3339Nano), reply.Author, "", reply.Body, reply.At)
		}
	}
	for _, commit := range commits {
		if person(commit.Login, commit.Bot) && !commit.At.After(job.MergedAt) {
			add(Commit, commit.SHA, commit.Login, commit.URL, commit.Message, commit.At)
		}
	}
	if struggle := struggled(job); struggle != "" {
		add(Struggle, "runs", "", "", struggle, job.MergedAt)
	}
	return found
}

func struggled(job JobFacts) string {
	var lines []string
	for _, run := range job.Runs {
		if run.Failed != "" {
			lines = append(lines, "A run failed at "+run.Failed)
		}
	}
	if job.StewardRuns > 0 {
		lines = append(lines, fmt.Sprintf("PR Steward queued %d fix runs.", job.StewardRuns))
	}
	return strings.Join(lines, "\n")
}

func evidenceID(job string, kind Kind, source string) string {
	sum := sha256.Sum256([]byte(job + "\x00" + string(kind) + "\x00" + source))
	return "ev_" + hex.EncodeToString(sum[:12])
}
