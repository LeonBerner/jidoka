package jobstore

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// IssueRef is how the job's pull request names the issue the job works on,
// which its steps get as JIDOKA_ISSUE: #12 for an issue in the job's own
// repository, owner/repo#12 for one in another repository on the same forge,
// and the identifier, such as ENG-123, for a Linear issue. It is empty for a
// job with no issue, such as a prompt, an automation or an eval, which must
// not show up on the issue of the job it replays.
func (s *Store) IssueRef(ctx context.Context, job Job) (string, error) {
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

// linearIdentifier is the form of a Linear issue's identifier: the team's key
// and the issue's number.
var linearIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*-[0-9]+$`)

// trackerIssueRef reads the issue of a tracker's job from the request key
// "<source>:<issue>" the poller gave it, the same key trackerMessage reads.
// A forge's issue is host/owner/name#12, or owner/name#12 on GitHub. Linear's
// key holds the issue's ID, so its identifier comes from the issue's link,
// https://linear.app/<workspace>/issue/ENG-123/<title>.
func trackerIssueRef(job Job, key string) string {
	issue, ok := strings.CutPrefix(key, job.Source+":")
	if !ok || issue == "" {
		return ""
	}
	if repoText, number, ok := strings.Cut(issue, "#"); ok {
		if n, err := strconv.Atoi(number); err != nil || n <= 0 {
			return ""
		}
		issueRepo, err := forge.ParseRepo(repoText)
		if err != nil {
			return ""
		}
		jobRepo, err := forge.ParseRepo(job.Repo)
		if err == nil && strings.EqualFold(issueRepo.String(), jobRepo.String()) {
			return "#" + number
		}
		if err == nil && strings.EqualFold(issueRepo.Host, jobRepo.Host) {
			return issueRepo.Path() + "#" + number
		}
		return ""
	}
	link, err := url.Parse(job.SourceURL)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(link.Path, "/"), "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "issue" && linearIdentifier.MatchString(parts[i+1]) {
			return parts[i+1]
		}
	}
	return ""
}
