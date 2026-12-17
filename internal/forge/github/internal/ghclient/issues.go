package ghclient

import (
	"context"
	"fmt"
	"time"
)

// IssueTextChangedAt reads when an issue's body or title last changed, whichever
// is later. It is zero when neither did since the issue was opened.
func (c *Client) IssueTextChangedAt(ctx context.Context, repository string, number int) (time.Time, error) {
	const operation = "read when the issue changed"
	query := fmt.Sprintf("query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) { issue(number: %d) { lastEditedAt timelineItems(last: 1, itemTypes: [RENAMED_TITLE_EVENT]) { nodes { ... on RenamedTitleEvent { createdAt } } } } } }", number)
	var data struct {
		Repository *struct {
			Issue *struct {
				LastEditedAt  *time.Time `json:"lastEditedAt"`
				TimelineItems struct {
					Nodes []struct {
						CreatedAt time.Time `json:"createdAt"`
					} `json:"nodes"`
				} `json:"timelineItems"`
			} `json:"issue"`
		} `json:"repository"`
	}
	if err := c.graphql(ctx, repository, operation, query, nil, &data); err != nil {
		return time.Time{}, err
	}
	if data.Repository == nil || data.Repository.Issue == nil {
		return time.Time{}, fmt.Errorf("%s: GitHub did not answer about %s#%d", operation, repository, number)
	}
	var changed time.Time
	issue := data.Repository.Issue
	if issue.LastEditedAt != nil {
		changed = *issue.LastEditedAt
	}
	for _, renamed := range issue.TimelineItems.Nodes {
		if renamed.CreatedAt.After(changed) {
			changed = renamed.CreatedAt
		}
	}
	return changed, nil
}
