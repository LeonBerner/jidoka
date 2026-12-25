package jobstore

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs/record"
)

var trackerIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*-[0-9]+$`)

// IssueRef reads the request key "<tracker>:<issue>", as trackerMessage does. An
// eval job has no issue, so its pull request never shows on the real issue.
func (s *Store) IssueRef(ctx context.Context, job record.Job) (string, error) {
	return s.IssueRefIn(ctx, job, job.Repo)
}

// A linked job's pull request names the issue of the job that planned it.
func (s *Store) IssueRefIn(ctx context.Context, job record.Job, repo string) (string, error) {
	switch {
	case job.Eval:
		return "", nil
	case job.IssueNumber > 0:
		return forgeIssueRef(repo, job.Repo, strconv.Itoa(job.IssueNumber)), nil
	case !record.FromTracker(job.Origin) || job.Origin != job.Source:
		return "", nil
	}
	key, err := s.RequestKey(ctx, job.ID)
	if err != nil {
		return "", err
	}
	issue, ok := strings.CutPrefix(key, job.Source+":")
	if !ok || issue == "" {
		return "", nil
	}
	if issueRepo, number, ok := strings.Cut(issue, "#"); ok {
		return forgeIssueRef(repo, issueRepo, number), nil
	}
	return identifierIn(job.SourceURL), nil
}

// A reference across repositories names the repository by owner/name, since a
// forge links only within itself.
func forgeIssueRef(jobRepo, repo, number string) string {
	if _, err := strconv.Atoi(number); err != nil || repo == "" {
		return ""
	}
	if strings.EqualFold(repo, jobRepo) {
		return "#" + number
	}
	parts := strings.Split(repo, "/")
	if len(parts) > 2 {
		parts = parts[len(parts)-2:]
	}
	return strings.Join(parts, "/") + "#" + number
}

// A tracker whose keys hold its own IDs, as Linear's do, has its identifier only
// in the link.
func identifierIn(link string) string {
	parsed, err := url.Parse(link)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "issue" && trackerIdentifier.MatchString(parts[i+1]) {
			return parts[i+1]
		}
	}
	return ""
}
