package jobstore

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// IssueRef is how a pull request of the job names the issue the job works on, so the forge
// or the tracker links the two: "#12" for an issue in the job's own repository,
// "owner/repo#12" for one in another, and a Linear issue's identifier, such as ENG-123. It is
// empty for a job that works on no issue, and for an eval job, whose pull request is closed
// unmerged and must not show up on the real issue.
//
// It reads the facts a tracker milestone reads (trackerMessage): a tracker's job has the
// tracker's name for its source and origin and the request key "<tracker>:<issue>". A job the
// job API started for an issue number has the number.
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
	issue, ok := strings.CutPrefix(key, job.Source+":")
	if !ok || issue == "" {
		return "", nil
	}
	return trackerIssueRef(job, issue), nil
}

// linearIdentifier is a Linear issue's identifier, its team's key and its number, as the
// issue's URL carries it: https://linear.app/<workspace>/issue/ENG-123/<title>.
var linearIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*-[0-9]+$`)

// issueNumber is the number of an issue on a forge.
var issueNumber = regexp.MustCompile(`^[1-9][0-9]*$`)

// trackerIssueRef names a tracker's issue, which the request key gives as issue. GitHub
// Issues and Forgejo give "<repository>#<number>", with the forge's host in front on
// Forgejo. Linear gives the issue's ID, which no pull request can name, so the identifier
// comes from the issue's URL.
func trackerIssueRef(job Job, issue string) string {
	if job.Source == "linear" {
		link, err := url.Parse(job.SourceURL)
		if err != nil {
			return ""
		}
		parts := strings.Split(strings.Trim(link.Path, "/"), "/")
		for index, part := range parts {
			if part == "issue" && index+1 < len(parts) && linearIdentifier.MatchString(parts[index+1]) {
				return strings.ToUpper(parts[index+1])
			}
		}
		return ""
	}
	repository, number, ok := strings.Cut(issue, "#")
	if !ok || repository == "" {
		return ""
	}
	if !issueNumber.MatchString(number) {
		return ""
	}
	if strings.EqualFold(repository, job.Repo) {
		return "#" + number
	}
	// A forge reaches an issue in another repository on the same forge by its path,
	// owner/repo, without the host.
	path := strings.Split(repository, "/")
	if len(path) < 2 {
		return ""
	}
	return path[len(path)-2] + "/" + path[len(path)-1] + "#" + number
}
