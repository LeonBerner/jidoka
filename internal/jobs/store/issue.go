package jobstore

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// trackerID is the form of an issue identifier a tracker such as Linear gives, ENG-123.
var trackerID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*-[0-9]+$`)

// IssueRef is how the pull request of a job names the issue it works on, so the forge and
// the tracker link the two: "#12" for an issue in the job's own repository, "owner/repo#12"
// for one in another, and the identifier, such as ENG-123, for a tracker that is not a
// forge. It is empty for a job with no issue, such as a prompt, schedule, trigger or eval
// job. It reads the same facts trackerMessage does: the job's issue number and the key of
// the request that made it.
func (s *Store) IssueRef(ctx context.Context, job Job) (string, error) {
	if job.IssueNumber != 0 {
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
	if repo, number, ok := strings.Cut(issue, "#"); ok {
		// A forge's issue, repo#number, as GitHub Issues and Forgejo give it.
		if _, err := strconv.ParseUint(number, 10, 31); err != nil || number[0] == '0' {
			return "", nil
		}
		if strings.EqualFold(repo, job.Repo) {
			return "#" + number, nil
		}
		ref, err := forge.ParseRepo(repo)
		if err != nil {
			return "", nil
		}
		return ref.Path() + "#" + number, nil
	}
	return linkedIdentifier(job.SourceURL), nil
}

// linkedIdentifier is the issue identifier in a tracker's link, such as ENG-123 in
// https://linear.app/acme/issue/ENG-123/title, or empty when the link names none.
func linkedIdentifier(link string) string {
	parsed, err := url.Parse(link)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "issue" && trackerID.MatchString(parts[i+1]) {
			return strings.ToUpper(parts[i+1])
		}
	}
	return ""
}
