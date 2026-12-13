package jobstore

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// RequestKey is the source key of the request that made a job, or empty when
// it has none.
func (s *Store) RequestKey(ctx context.Context, jobID string) (string, error) {
	key, err := s.pool.GetRequestKey(ctx, sqlitedb.GetRequestKeyParams{JobID: jobID, Kind: EntryRequest})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return key.String, err
}

// IssueRef is how the pull request of a job names the issue the job works on, or empty for a
// job that works on none: #12 for an issue in the job's own repository, owner/repo#12 for one
// in another, and the identifier, such as ENG-123, for a Linear issue. It reads the same facts
// as trackerMessage: a tracker's request key, or the issue number the job API was given. An
// eval job names none, since its pull request is closed unmerged.
func (s *Store) IssueRef(ctx context.Context, job Job) (string, error) {
	if job.Eval || job.Source == OriginEval {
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
	return issueRef(job, issue), nil
}

// issueRef names a tracker's issue, the part of the request key after "<source>:". GitHub
// Issues and Forgejo key an issue as its repository and number, such as host/owner/repo#12.
// Linear keys it by its internal ID, so its identifier comes from the issue's link,
// https://linear.app/<workspace>/issue/ENG-123/<title>.
func issueRef(job Job, issue string) string {
	if repo, number, ok := strings.Cut(issue, "#"); ok {
		if _, err := strconv.Atoi(number); err != nil {
			return ""
		}
		if strings.EqualFold(repo, job.Repo) {
			return "#" + number
		}
		if parts := strings.Split(repo, "/"); len(parts) > 2 {
			repo = strings.Join(parts[len(parts)-2:], "/")
		}
		return repo + "#" + number
	}
	link, err := url.Parse(job.SourceURL)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(link.Path, "/"), "/")
	for index, part := range parts {
		if part == "issue" && index+1 < len(parts) && linearIdentifier.MatchString(parts[index+1]) {
			return parts[index+1]
		}
	}
	return ""
}

// linearIdentifier is a Linear issue's identifier: its team's key and its number.
var linearIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*-[0-9]+$`)
