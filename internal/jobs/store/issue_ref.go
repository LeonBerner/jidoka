package jobstore

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// IssueRef is how the job's pull request names the issue the job works on, for
// steps to read as JIDOKA_ISSUE: #12 for an issue in the job's own repository,
// owner/repo#12 for one in another, and the identifier, such as ENG-123, for a
// Linear issue. It is empty for a job that works on no issue, and for an eval
// job, whose pull request is never merged and must not show on the real issue.
func (s *Store) IssueRef(ctx context.Context, job Job) (string, error) {
	if job.Origin == OriginEval || job.Eval {
		return "", nil
	}
	key := ""
	if fromTracker(job.Origin) && job.Origin == job.Source {
		found, err := s.pool.GetRequestKey(ctx, sqlitedb.GetRequestKeyParams{JobID: job.ID, Kind: EntryRequest})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		key = found.String
	}
	return issueRef(job, key), nil
}

// issueRef works the reference out from the same facts trackerMessage uses: a
// tracker job's request key, "<source>:<issue>", and otherwise the job's
// IssueNumber in its own repository.
func issueRef(job Job, requestKey string) string {
	if issue, ok := strings.CutPrefix(requestKey, job.Source+":"); ok && issue != "" && fromTracker(job.Origin) && job.Origin == job.Source {
		// A forge's issue is <repository>#<number>, its repository being
		// owner/name on GitHub and host/owner/name elsewhere.
		if repo, number, ok := strings.Cut(issue, "#"); ok {
			if n, err := strconv.Atoi(number); err != nil || n <= 0 || repo == "" {
				return ""
			}
			if strings.EqualFold(repo, job.Repo) {
				return "#" + number
			}
			// The keyword names another repository by owner/name alone.
			parts := strings.Split(repo, "/")
			if len(parts) < 2 {
				return ""
			}
			return strings.Join(parts[len(parts)-2:], "/") + "#" + number
		}
		// Any other tracker's key holds its own ID, and the link shows the
		// identifier people use, such as Linear's ENG-123.
		return linearIdentifier(job.SourceURL)
	}
	if job.IssueNumber > 0 {
		return "#" + strconv.Itoa(job.IssueNumber)
	}
	return ""
}

// linearIdentifier is the identifier in a Linear issue's link,
// https://linear.app/<workspace>/issue/<identifier>/<slug>, or empty.
func linearIdentifier(link string) string {
	parsed, err := url.Parse(link)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "issue" && linearID(parts[i+1]) {
			return parts[i+1]
		}
	}
	return ""
}

// linearID reports whether text looks like TEAM-123.
func linearID(text string) bool {
	team, number, ok := strings.Cut(text, "-")
	if !ok || team == "" || number == "" {
		return false
	}
	for _, r := range team {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	n, err := strconv.Atoi(number)
	return err == nil && n > 0 && strconv.Itoa(n) == number
}
