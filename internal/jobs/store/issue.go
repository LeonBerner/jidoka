package jobstore

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// trackerLinear is the name of the Linear tracker, whose request keys name the
// issue by its ID and not by the identifier people and pull requests use.
const trackerLinear = "linear"

// linearIdentifier is the form of a Linear issue's identifier, such as ENG-123.
var linearIdentifier = regexp.MustCompile(`^[A-Za-z0-9]+-[0-9]+$`)

// trackerIssue is the issue a job that came from a tracker works on, as its
// request key "<source>:<issue>" names it, or empty for a job that did not
// come from one. A tracker's job has the tracker's name for its source and
// origin.
func trackerIssue(ctx context.Context, q queries, job Job) (string, error) {
	if !fromTracker(job.Origin) || job.Origin != job.Source {
		return "", nil
	}
	key, err := q.GetRequestKey(ctx, sqlitedb.GetRequestKeyParams{JobID: job.ID, Kind: EntryRequest})
	if err != nil {
		return "", fmt.Errorf("find the issue of job %s: %w", job.ID, err)
	}
	issue, ok := strings.CutPrefix(key.String, job.Source+":")
	if !ok {
		return "", nil
	}
	return issue, nil
}

// issueRef is how the job's pull request names the issue it works on, so the
// forge and the tracker link the two: #12 for an issue of the job's own
// repository, owner/repo#12 for one of another, and the identifier, such as
// ENG-123, for a Linear issue. It is empty for a job that works on no issue,
// and for an eval job, whose pull request is never merged.
func issueRef(ctx context.Context, q queries, job Job) (string, error) {
	if job.Eval || job.Origin == OriginEval {
		return "", nil
	}
	if job.IssueNumber > 0 {
		return "#" + strconv.Itoa(job.IssueNumber), nil
	}
	issue, err := trackerIssue(ctx, q, job)
	if err != nil || issue == "" {
		return "", err
	}
	if job.Source == trackerLinear {
		return linearIssueIdentifier(job.SourceURL), nil
	}
	return repoIssueRef(job.Repo, issue), nil
}

// repoIssueRef is a forge issue, named host/owner/repo#12 or owner/repo#12,
// as a pull request in repo names it.
func repoIssueRef(repo, issue string) string {
	at := strings.LastIndex(issue, "#")
	if at <= 0 {
		return ""
	}
	path, number := issue[:at], issue[at+1:]
	if n, err := strconv.Atoi(number); err != nil || n <= 0 {
		return ""
	}
	if strings.EqualFold(path, repo) {
		return "#" + number
	}
	// A forge names another repository by its owner and name, not its host.
	if parts := strings.Split(path, "/"); len(parts) > 2 {
		path = strings.Join(parts[len(parts)-2:], "/")
	}
	return path + "#" + number
}

// linearIssueIdentifier reads the identifier from a Linear issue's link,
// https://linear.app/<workspace>/issue/<identifier>/<title>, or is empty when
// the link names none.
func linearIssueIdentifier(link string) string {
	parsed, err := url.Parse(link)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "issue" && linearIdentifier.MatchString(parts[i+1]) {
			return strings.ToUpper(parts[i+1])
		}
	}
	return ""
}
