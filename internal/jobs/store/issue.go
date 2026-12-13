package jobstore

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Issue is how a job's pull request names the issue the job works on, as its
// forge and tracker read a closing line: "#12" for an issue in the job's own
// repository, "owner/repo#12" for one in another, and the identifier, such as
// ENG-123, for a Linear issue. It is empty for a job with no issue, and for an
// eval job, whose pull request is closed unmerged and must not show on the
// issue.
func (s *Store) Issue(ctx context.Context, job Job) (string, error) {
	if job.Eval {
		return "", nil
	}
	if job.IssueNumber > 0 {
		return "#" + strconv.Itoa(job.IssueNumber), nil
	}
	if !fromTracker(job.Origin) || job.Origin != job.Source {
		return "", nil
	}
	key, err := s.RequestKey(ctx, job.ID)
	if err != nil {
		return "", err
	}
	return trackerIssueRef(job, key), nil
}

// trackerIssueRef reads the issue of a tracker's job from the same facts
// trackerMessage uses: the request key "<source>:<issue>" the poller gave it.
// GitHub Issues and Forgejo key an issue as "<repository>#<number>"; Linear
// keys it by an ID no forge reads, so its identifier comes from the issue's
// link, https://linear.app/<workspace>/issue/<identifier>/<slug>.
func trackerIssueRef(job Job, key string) string {
	issue, ok := strings.CutPrefix(key, job.Source+":")
	if !ok || issue == "" {
		return ""
	}
	if repository, number, ok := cutIssueNumber(issue); ok {
		if strings.EqualFold(repository, job.Repo) {
			return "#" + number
		}
		// A forge reads owner/repo#N across repositories, without the host.
		parts := strings.Split(repository, "/")
		if len(parts) < 2 {
			return ""
		}
		return strings.Join(parts[len(parts)-2:], "/") + "#" + number
	}
	return identifierFromLink(job.SourceURL)
}

// cutIssueNumber splits "<repository>#<number>".
func cutIssueNumber(issue string) (string, string, bool) {
	at := strings.LastIndexByte(issue, '#')
	if at <= 0 {
		return "", "", false
	}
	number := issue[at+1:]
	if n, err := strconv.Atoi(number); err != nil || n <= 0 || strconv.Itoa(n) != number {
		return "", "", false
	}
	return issue[:at], number, true
}

// issueIdentifier is a tracker's identifier for an issue, such as ENG-123.
var issueIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*-[1-9][0-9]*$`)

// identifierFromLink reads the identifier from the path segment after "issue"
// in an issue's link, or is empty when the link has none.
func identifierFromLink(link string) string {
	parsed, err := url.Parse(link)
	if err != nil {
		return ""
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for index := 0; index+1 < len(segments); index++ {
		if segments[index] == "issue" && issueIdentifier.MatchString(segments[index+1]) {
			return strings.ToUpper(segments[index+1])
		}
	}
	return ""
}
