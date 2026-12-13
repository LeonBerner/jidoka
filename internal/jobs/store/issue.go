package jobstore

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// trackerIdentifier is an issue's identifier in a tracker that numbers issues
// per team, such as Linear's ENG-123.
var trackerIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*-[0-9]+$`)

// issueRef is how a pull request names the issue a job works on, which the
// run gives its steps as JIDOKA_ISSUE: #12 for an issue in the job's own
// repository, owner/repo#12 for one in another, the identifier, such as
// ENG-123, for a tracker's issue that has no number on the forge, and empty
// for a job that has no issue, such as an eval, a prompt or a schedule's job.
// It reads the facts trackerMessage reads: the request key a tracker's poller
// gave the job, or the issue number of a job the job API started for an issue.
func issueRef(job Job, requestKey string) string {
	if job.Source == OriginEval {
		return ""
	}
	if fromTracker(job.Origin) && job.Origin == job.Source {
		if issue, ok := strings.CutPrefix(requestKey, job.Source+":"); ok && issue != "" {
			return trackerIssueRef(job, issue)
		}
		return ""
	}
	if job.IssueNumber > 0 {
		return "#" + strconv.Itoa(job.IssueNumber)
	}
	return ""
}

// trackerIssueRef names a tracker's issue: repo#number for a forge's issue,
// such as GitHub Issues' and Forgejo's, and otherwise the identifier in the
// issue's link, such as Linear's /issue/ENG-123/, whose key holds only an ID
// people never see.
func trackerIssueRef(job Job, issue string) string {
	if at := strings.LastIndex(issue, "#"); at > 0 {
		repo, number := issue[:at], issue[at+1:]
		if n, err := strconv.Atoi(number); err != nil || n <= 0 {
			return ""
		}
		if strings.EqualFold(repo, job.Repo) {
			return "#" + number
		}
		// A Forgejo repository starts with its host, which a reference omits.
		parts := strings.Split(repo, "/")
		if len(parts) < 2 {
			return ""
		}
		return strings.Join(parts[len(parts)-2:], "/") + "#" + number
	}
	link, err := url.Parse(job.SourceURL)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(link.Path, "/"), "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "issue" && trackerIdentifier.MatchString(parts[i+1]) {
			return parts[i+1]
		}
	}
	return ""
}
