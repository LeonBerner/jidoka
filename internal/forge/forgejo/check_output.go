package forgejo

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
)

const maxLogBytes = 1 << 20

// actionsJobLink is the link of a commit status that is a Forgejo Actions job.
// The link holds the run's number in the repository, and the job's place among
// the run's jobs.
var actionsJobLink = regexp.MustCompile(`/([^/]+/[^/]+)/actions/runs/([0-9]+)/jobs/([0-9]+)(?:[/?#]|$)`)

// CheckOutput reads a commit status's description and, for a Forgejo Actions
// job, the end of the job's log. Forgejo before v16 does not give out logs.
func (f *Forge) CheckOutput(ctx context.Context, repo forge.RepoRef, number int, check forge.Check) (forge.CheckOutput, error) {
	var output forge.CheckOutput
	statuses, err := f.client.headStatuses(ctx, repo, number)
	if err != nil {
		return output, err
	}
	at := slices.IndexFunc(statuses, func(status commitStatus) bool {
		return status.Context == check.Name && status.TargetURL == check.Link
	})
	if at < 0 {
		return output, forge.ErrNoCheckOutput
	}
	output.Summary = statuses[at].Description
	job := actionsJobLink.FindStringSubmatch(check.Link)
	if job != nil && strings.EqualFold(job[1], repo.Path()) {
		index, _ := strconv.Atoi(job[3])
		output.Log, output.Truncated, err = f.client.jobLog(ctx, repo, job[2], index)
		if err != nil && !forge.IsNotFound(err) {
			return output, err
		}
	}
	if output.Empty() {
		return output, forge.ErrNoCheckOutput
	}
	return output, nil
}

// RerunCheck cannot run a check again: Forgejo's API has no call that runs a
// job of Forgejo Actions again.
func (f *Forge) RerunCheck(context.Context, forge.RepoRef, int, forge.Check) error {
	return forge.ErrCannotRerun
}

// jobLog reads the end of a job's log, and whether its start was cut off.
func (c *client) jobLog(ctx context.Context, repo forge.RepoRef, runNumber string, jobIndex int) (string, bool, error) {
	actions := repoPath(repo) + "/actions"
	var runs struct {
		Runs []struct {
			ID     int64 `json:"id"`
			Number int64 `json:"index_in_repo"`
		} `json:"workflow_runs"`
	}
	if err := c.do(ctx, http.MethodGet, actions+"/runs", url.Values{"run_number": {runNumber}}, nil, &runs); err != nil {
		return "", false, err
	}
	for _, run := range runs.Runs {
		if strconv.FormatInt(run.Number, 10) != runNumber {
			continue
		}
		var jobs []struct {
			ID int64 `json:"id"`
		}
		if err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/runs/%d/jobs", actions, run.ID), nil, nil, &jobs); err != nil {
			return "", false, err
		}
		if jobIndex >= len(jobs) {
			return "", false, nil
		}
		header := http.Header{"Accept": {"text/plain"}, "Range": {fmt.Sprintf("bytes=-%d", maxLogBytes)}}
		log, err := c.sendWith(ctx, http.MethodGet, fmt.Sprintf("%s/jobs/%d/logs", actions, jobs[jobIndex].ID), nil, nil, header)
		if err != nil || len(log) < maxLogBytes {
			return string(log), false, err
		}
		// The first line is most likely cut in two.
		_, text, _ := strings.Cut(string(log), "\n")
		return text, true, nil
	}
	return "", false, nil
}
