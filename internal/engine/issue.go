package engine

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// issueRef is the issue a job's pull request names, which a run carries as
// RunRequest.Issue: #12 for an issue in the job's own repository, owner/repo#12
// for one in another, and the identifier, such as ENG-123, for a Linear issue.
// It is empty for a job with no issue. An eval job has none, since the store
// gives it no issue number and its source is no tracker, so its pull request,
// which is closed unmerged, never shows up on the real issue.
func (e *Engine) issueRef(ctx context.Context, job jobstore.Job) (string, error) {
	if job.IssueNumber > 0 {
		return "#" + strconv.Itoa(job.IssueNumber), nil
	}
	key, err := e.Store.RequestKey(ctx, job.ID)
	if err != nil {
		return "", fmt.Errorf("find the issue of job %s: %w", job.ID, err)
	}
	issue := job.TrackerIssue(key)
	if issue == "" {
		return "", nil
	}
	var ref string
	if repo, number, ok := strings.Cut(issue, "#"); ok {
		ref = forgeIssueRef(job.Repo, repo, number)
	} else {
		ref = trackerIdentifier(job.SourceURL)
	}
	if runnerv1.ValidateIssue(ref) != nil {
		return "", nil
	}
	return ref, nil
}

// forgeIssueRef names issue number of repository issueRepo from a pull
// request in jobRepo: by its number alone in the same repository, and with
// owner/repo in front in another on the same forge. An issue on another forge
// cannot be named, so it is empty.
func forgeIssueRef(jobRepo, issueRepo, number string) string {
	job, err := forge.ParseRepo(jobRepo)
	if err != nil {
		return ""
	}
	issue, err := forge.ParseRepo(issueRepo)
	if err != nil || !strings.EqualFold(job.Host, issue.Host) {
		return ""
	}
	if strings.EqualFold(job.Path(), issue.Path()) {
		return "#" + number
	}
	return issue.Path() + "#" + number
}

// trackerIdentifier reads an issue's identifier, such as ENG-123, from its
// link on Linear, https://linear.app/<workspace>/issue/<identifier>/<title>,
// or is empty for any other link.
func trackerIdentifier(link string) string {
	parsed, err := url.Parse(link)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for i, part := range parts {
		if part == "issue" && i+1 < len(parts) && strings.Contains(parts[i+1], "-") {
			return parts[i+1]
		}
	}
	return ""
}
