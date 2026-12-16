package lessons

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// maxQuote caps a quote, so one long comment cannot crowd out the rest.
const maxQuote = 2000

// JobFacts is what Jidoka knows of one merged job, beside what its forge
// says.
type JobFacts struct {
	JobID    string
	Repo     string
	PRURL    string
	MergedAt time.Time
	// Replies are the replies people left in the job's log.
	Replies []Note
	// Runs are the job's runs, oldest first, without its merge gate runs,
	// which judge a change and make none.
	Runs []Run
	// StewardRuns counts the fix runs PR Steward queued.
	StewardRuns int
}

// Note is one reply in a job's log.
type Note struct {
	Author string
	Body   string
	At     time.Time
}

// Run is one of a job's runs.
type Run struct {
	QueuedAt time.Time
	// Failed names the step a failed run failed at, with its error.
	Failed string
}

// Corrections is the evidence one merged job gives. A comment or reply counts
// only when a commit or a run followed it before the merge, so a remark that
// changed nothing counts for nothing. A person's own commit on the branch
// counts as it is. Bots, Jidoka's own account and people who may not start
// jobs count for nothing. Replies count without asking mayStart, because only
// someone who may start jobs can reply to one. The runs' struggle, when they
// had any, is one more piece of evidence.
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
			Quote:  quote(text),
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

// struggled says what the job's runs went through, or nothing when they went
// through nothing worth saying.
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

// quote masks secrets in text and caps it at maxQuote bytes, on a character's
// edge.
func quote(text string) string {
	text = strings.TrimSpace(runnerv1.MaskSecrets(text))
	if len(text) <= maxQuote {
		return text
	}
	cut := maxQuote
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "…"
}
