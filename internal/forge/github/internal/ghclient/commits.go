package ghclient

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// maxCommitQuery is how many commits one query asks for.
const maxCommitQuery = 100

// MergedPRs leaves out a pull request of another repository. GitHub also names
// the pull requests of a fork's parent, and their numbers mean nothing here.
func (c *Client) MergedPRs(ctx context.Context, repository string, commits []string) (map[string][]int, error) {
	merged := map[string][]int{}
	for len(commits) > 0 {
		batch := commits[:min(len(commits), maxCommitQuery)]
		commits = commits[len(batch):]
		if err := c.mergedPRs(ctx, repository, batch, merged); err != nil {
			return nil, err
		}
	}
	return merged, nil
}

func (c *Client) mergedPRs(ctx context.Context, repository string, commits []string, merged map[string][]int) error {
	const operation = "read the pull requests of commits"
	query := strings.Builder{}
	query.WriteString("query($owner: String!, $name: String!")
	fields := make([]string, len(commits))
	for i, commit := range commits {
		fmt.Fprintf(&query, ", $c%d: GitObjectID!", i)
		fields[i] = fmt.Sprintf("c%d=%s", i, commit)
	}
	query.WriteString(") { repository(owner: $owner, name: $name) { nameWithOwner")
	for i := range commits {
		fmt.Fprintf(&query, " c%d: object(oid: $c%d) { ... on Commit { associatedPullRequests(first: 20) { nodes { number merged repository { nameWithOwner } } } } }", i, i)
	}
	query.WriteString(" } }")
	var data struct {
		Repository map[string]json.RawMessage `json:"repository"`
	}
	if err := c.graphql(ctx, repository, operation, query.String(), fields, &data); err != nil {
		return err
	}
	var name string
	if err := decode(operation, data.Repository["nameWithOwner"], &name); err != nil {
		return err
	}
	for i, commit := range commits {
		// GitHub answers null for a commit that it does not know.
		var found *struct {
			AssociatedPullRequests struct {
				Nodes []struct {
					Number     int  `json:"number"`
					Merged     bool `json:"merged"`
					Repository struct {
						NameWithOwner string `json:"nameWithOwner"`
					} `json:"repository"`
				} `json:"nodes"`
			} `json:"associatedPullRequests"`
		}
		if err := decode(operation, data.Repository[fmt.Sprintf("c%d", i)], &found); err != nil {
			return err
		}
		if found == nil {
			continue
		}
		for _, pr := range found.AssociatedPullRequests.Nodes {
			if pr.Merged && pr.Repository.NameWithOwner == name {
				merged[commit] = append(merged[commit], pr.Number)
			}
		}
	}
	return nil
}
