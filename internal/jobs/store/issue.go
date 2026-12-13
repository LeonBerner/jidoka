package jobstore

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// IssueRef is the job's issue as a pull request's body names it, so the forge
// or the tracker links the pull request and closes the issue on merge: "#12"
// for an issue in the job's own repository, "owner/repo#12" for one in another
// repository on the same forge, or a tracker's identifier such as "ENG-123".
// It is empty for a job with no issue, such as a prompt, a schedule's or an
// eval job, and for an issue the pull request cannot name.
func (s *Store) IssueRef(ctx context.Context, job Job) (string, error) {
	var key string
	if fromTracker(job.Origin) && job.Origin == job.Source {
		var err error
		if key, err = s.RequestKey(ctx, job.ID); err != nil {
			return "", err
		}
	}
	return issueRef(job, key), nil
}

// trackerIdentifier is an issue's identifier in a tracker such as Linear: the
// team's key and the issue's number.
var trackerIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*-[0-9]+$`)

// issueRef reads the job's issue from the facts trackerMessage uses: a
// tracker's job's request key "<source>:<issue>", or the issue number a job
// started from an issue keeps.
func issueRef(job Job, requestKey string) string {
	if job.Origin == OriginEval {
		return ""
	}
	if !fromTracker(job.Origin) || job.Origin != job.Source {
		if job.IssueNumber > 0 {
			return "#" + strconv.Itoa(job.IssueNumber)
		}
		return ""
	}
	issue, ok := strings.CutPrefix(requestKey, job.Source+":")
	if !ok || issue == "" {
		return ""
	}
	if repository, number, ok := cutForgeIssue(issue); ok {
		return forgeIssueRef(job.Repo, repository, number)
	}
	return trackerIssueRef(job.SourceURL)
}

// cutForgeIssue splits a forge's issue, "owner/repo#12" or
// "host/owner/repo#12", into its repository and number.
func cutForgeIssue(issue string) (forge.RepoRef, int, bool) {
	at := strings.LastIndex(issue, "#")
	if at < 0 {
		return forge.RepoRef{}, 0, false
	}
	repository, err := forge.ParseRepo(issue[:at])
	if err != nil {
		return forge.RepoRef{}, 0, false
	}
	number, err := strconv.Atoi(issue[at+1:])
	if err != nil || number <= 0 {
		return forge.RepoRef{}, 0, false
	}
	return repository, number, true
}

// forgeIssueRef names issue number of repository from a pull request in
// jobRepo: "#12" in the same repository, "owner/repo#12" in another on the
// same forge, and nothing on another forge, whose issues a pull request
// cannot close.
func forgeIssueRef(jobRepo string, repository forge.RepoRef, number int) string {
	job, err := forge.ParseRepo(jobRepo)
	if err != nil || !strings.EqualFold(job.Host, repository.Host) {
		return ""
	}
	if strings.EqualFold(job.Path(), repository.Path()) {
		return "#" + strconv.Itoa(number)
	}
	return repository.Path() + "#" + strconv.Itoa(number)
}

// trackerIssueRef reads a tracker's identifier from its issue's link, as in
// Linear's https://linear.app/<workspace>/issue/ENG-123/<title>. The request
// key holds the tracker's internal ID, which no pull request names.
func trackerIssueRef(link string) string {
	parsed, err := url.Parse(link)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for index, part := range parts[:len(parts)-1] {
		if part == "issue" && trackerIdentifier.MatchString(parts[index+1]) {
			return strings.ToUpper(parts[index+1])
		}
	}
	return ""
}
