package jobstore

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// trackerIdentifier is the form of an issue's identifier on a tracker that
// is not a forge, such as Linear's ENG-123.
var trackerIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*-[0-9]+$`)

// IssueRef is how the job's pull request names the issue the job works on, or
// empty when it works on none. It is:
//   - #12 for an issue in the job's own repository
//   - owner/repo#12 for one in another repository
//   - the identifier, such as ENG-123, for an issue on a tracker that is not a
//     forge
//
// A job made from an issue number has its issue. A tracker's job has the issue
// in its request key, "<tracker>:<issue>", the same fact trackerMessage reads.
// An eval job has none, so its pull request never shows on the real issue.
func (s *Store) IssueRef(ctx context.Context, job Job) (string, error) {
	return s.IssueRefIn(ctx, job, job.Repo)
}

// IssueRefIn is how a pull request in repo names the issue job works on, as
// IssueRef names it from the job's own. A linked job's pull request names the
// issue of the job that planned it.
func (s *Store) IssueRefIn(ctx context.Context, job Job, repo string) (string, error) {
	switch {
	case job.Eval:
		return "", nil
	case job.IssueNumber > 0:
		return forgeIssueRef(repo, job.Repo, strconv.Itoa(job.IssueNumber)), nil
	case !fromTracker(job.Origin) || job.Origin != job.Source:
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

// forgeIssueRef names issue number of repo from a pull request in jobRepo.
// A repository is [host/]owner/name, and a reference across repositories
// names it by owner/name, since a forge links only within itself.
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

// identifierIn reads an issue's identifier from its link. The link names it as
// the segment after /issue/, such as `https://linear.app/acme/issue/ENG-123/title`.
// A tracker whose keys hold its own IDs, as Linear's do, has its identifier
// only there.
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
