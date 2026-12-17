package ghclient

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
)

// Approvals are the approvals of a pull request that stand and count towards
// its rules.
type Approvals struct {
	// By are the accounts' IDs.
	By []string
	// Required is how many the base branch's rules want, as far as GitHub says.
	// It is 0 when GitHub does not.
	Required int
}

// Approvals reads only those of people who may write, since GitHub counts no
// others. The rules are in two places: a branch protection rule, which GitHub
// shows as it applies to the account that asks, and rulesets.
func (c *Client) Approvals(ctx context.Context, repository string, number int) (Approvals, error) {
	const operation = "read approvals"
	query := fmt.Sprintf(`query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) { pullRequest(number: %d) { baseRefName baseRef { refUpdateRule { requiredApprovingReviewCount } } latestOpinionatedReviews(first: 100, writersOnly: true) { nodes { state author { ... on User { databaseId } } } } } } }`, number)
	var data struct {
		Repository struct {
			PullRequest *struct {
				BaseRefName string `json:"baseRefName"`
				BaseRef     *struct {
					RefUpdateRule *struct {
						Required int `json:"requiredApprovingReviewCount"`
					} `json:"refUpdateRule"`
				} `json:"baseRef"`
				Reviews struct {
					Nodes []struct {
						State  string `json:"state"`
						Author *struct {
							ID int64 `json:"databaseId"`
						} `json:"author"`
					} `json:"nodes"`
				} `json:"latestOpinionatedReviews"`
			} `json:"pullRequest"`
		} `json:"repository"`
	}
	if err := c.graphql(ctx, repository, operation, query, nil, &data); err != nil {
		return Approvals{}, err
	}
	pr := data.Repository.PullRequest
	if pr == nil {
		return Approvals{}, &Error{Kind: ErrorMalformed, Operation: operation, Detail: "GitHub did not answer about the pull request"}
	}
	var found Approvals
	for _, review := range pr.Reviews.Nodes {
		if review.State != "APPROVED" {
			continue
		}
		id := ""
		if review.Author != nil && review.Author.ID > 0 {
			id = strconv.FormatInt(review.Author.ID, 10)
		}
		found.By = append(found.By, id)
	}
	if pr.BaseRef != nil && pr.BaseRef.RefUpdateRule != nil {
		found.Required = pr.BaseRef.RefUpdateRule.Required
	}
	var pages [][]struct {
		Type       string `json:"type"`
		Parameters struct {
			Required int `json:"required_approving_review_count"`
		} `json:"parameters"`
	}
	err := c.pages(ctx, repository, operation, fmt.Sprintf("repos/%s/rules/branches/%s", repository, url.PathEscape(pr.BaseRefName)), &pages)
	// GitHub refuses to list rulesets where the plan has none.
	if err != nil && !IsPermanentClientError(err) {
		return Approvals{}, err
	}
	for _, rule := range slices.Concat(pages...) {
		if rule.Type == "pull_request" {
			found.Required = max(found.Required, rule.Parameters.Required)
		}
	}
	return found, nil
}
