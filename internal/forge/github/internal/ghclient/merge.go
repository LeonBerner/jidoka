package ghclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// MergeQueue says whether the base branch of a pull request has a merge queue,
// and whether the pull request is in it.
type MergeQueue struct {
	Enabled bool `json:"isMergeQueueEnabled"`
	Queued  bool `json:"isInMergeQueue"`
}

// MergeQueue reads what gh pr view does not show.
func (c *Client) MergeQueue(ctx context.Context, repository string, number int) (MergeQueue, error) {
	const operation = "read merge queue"
	query := fmt.Sprintf(`query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) { pullRequest(number: %d) { isMergeQueueEnabled isInMergeQueue } } }`, number)
	var data struct {
		Repository struct {
			PullRequest *MergeQueue `json:"pullRequest"`
		} `json:"repository"`
	}
	if err := c.graphql(ctx, repository, operation, query, nil, &data); err != nil {
		return MergeQueue{}, err
	}
	if data.Repository.PullRequest == nil {
		return MergeQueue{}, &Error{Kind: ErrorMalformed, Operation: operation, Detail: "GitHub did not answer about the pull request"}
	}
	return *data.Repository.PullRequest, nil
}

// MergePR uses the first of a merge commit, a squash and a rebase that the
// repository allows. It uses a merge commit when the settings cannot be read,
// so GitHub's answer says what is wrong.
//
// Where the base branch has a merge queue, gh puts the pull request in the
// queue and refuses --delete-branch. The branch must then stay until the
// queue merges it.
func (c *Client) MergePR(ctx context.Context, repository string, number int, head string) (forge.MergeResult, error) {
	if err := validRepository(repository); err != nil {
		return forge.MergeResult{}, err
	}
	queue, err := c.MergeQueue(ctx, repository, number)
	if err != nil {
		return forge.MergeResult{}, err
	}
	if queue.Queued {
		return forge.MergeResult{Queued: true}, nil
	}
	args := []string{"pr", "merge", strconv.Itoa(number), "--repo", repository, "--" + c.mergeMethod(ctx, repository)}
	if !queue.Enabled {
		args = append(args, "--delete-branch")
	}
	args = append(args, "--match-head-commit", head)
	if _, err := c.run(ctx, repository, "merge pull request", nil, args...); err != nil {
		return forge.MergeResult{}, err
	}
	sha := c.mergeCommitSHA(ctx, repository, number)
	return forge.MergeResult{Queued: queue.Enabled && sha == "", MergeSHA: sha}, nil
}

// DeleteBranch deletes the branch of a merged pull request, unless the
// repository deletes branches on a merge itself.
func (c *Client) DeleteBranch(ctx context.Context, repository string, number int) error {
	if err := validRepository(repository); err != nil {
		return err
	}
	output, err := c.run(ctx, repository, "read pull request", nil, "pr", "view", strconv.Itoa(number), "--repo", repository, "--json", "state,headRefName,isCrossRepository")
	if err != nil {
		return err
	}
	var pr struct {
		State             string `json:"state"`
		HeadRefName       string `json:"headRefName"`
		IsCrossRepository bool   `json:"isCrossRepository"`
	}
	if err := decode("read pull request", output, &pr); err != nil {
		return err
	}
	if pr.State != StateMerged || pr.IsCrossRepository {
		return nil
	}
	var settings struct {
		DeleteBranchOnMerge bool `json:"delete_branch_on_merge"`
	}
	if err := c.REST(ctx, repository, "read merge settings", http.MethodGet, "repos/"+repository, nil, &settings); err != nil {
		return err
	}
	if settings.DeleteBranchOnMerge {
		return nil
	}
	return c.deleteBranch(ctx, repository, pr.HeadRefName)
}

// GitHub answers 422 for a branch already gone.
func (c *Client) deleteBranch(ctx context.Context, repository, branch string) error {
	_, err := c.run(ctx, repository, "delete branch", nil, "api", "--method", "DELETE", fmt.Sprintf("repos/%s/git/refs/heads/%s", repository, escapeBranch(branch)))
	if status := HTTPStatus(err); status == http.StatusNotFound || status == http.StatusUnprocessableEntity {
		return nil
	}
	return err
}

func (c *Client) mergeCommitSHA(ctx context.Context, repository string, number int) string {
	output, err := c.run(ctx, repository, "read merge commit", nil, "pr", "view", strconv.Itoa(number), "--repo", repository, "--json", "mergeCommit")
	if err != nil {
		return ""
	}
	var pr struct {
		MergeCommit *struct {
			OID string `json:"oid"`
		} `json:"mergeCommit"`
	}
	if json.Unmarshal(output, &pr) != nil || pr.MergeCommit == nil {
		return ""
	}
	return strings.TrimSpace(pr.MergeCommit.OID)
}

func (c *Client) mergeMethod(ctx context.Context, repository string) string {
	const fallback = "merge"
	output, err := c.run(ctx, repository, "read merge settings", nil, "api", "--method", "GET", "repos/"+repository)
	if err != nil {
		return fallback
	}
	var settings struct {
		AllowMergeCommit *bool `json:"allow_merge_commit"`
		AllowSquashMerge *bool `json:"allow_squash_merge"`
		AllowRebaseMerge *bool `json:"allow_rebase_merge"`
	}
	if json.Unmarshal(output, &settings) != nil {
		return fallback
	}
	for _, method := range []struct {
		name    string
		allowed *bool
	}{
		{"merge", settings.AllowMergeCommit},
		{"squash", settings.AllowSquashMerge},
		{"rebase", settings.AllowRebaseMerge},
	} {
		if method.allowed != nil && *method.allowed {
			return method.name
		}
	}
	return fallback
}
