package ghclient

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
)

// RequiredCheckNames reads the names of the checks that the rules of a pull
// request's base branch require, whether or not they ran. It takes the union
// of the rulesets and the classic branch protection. The rules apply to every
// account, even one that may bypass them.
func (c *Client) RequiredCheckNames(ctx context.Context, repository string, number int) ([]string, error) {
	const operation = "read required checks"
	base, err := c.baseBranch(ctx, repository, number)
	if err != nil {
		return nil, err
	}
	var pages [][]struct {
		Type       string `json:"type"`
		Parameters struct {
			Checks []struct {
				Context string `json:"context"`
			} `json:"required_status_checks"`
		} `json:"parameters"`
	}
	err = c.pages(ctx, repository, operation, fmt.Sprintf("repos/%s/rules/branches/%s", repository, url.PathEscape(base)), &pages)
	// GitHub refuses to list rulesets where the plan has none.
	if err != nil && !IsPermanentClientError(err) {
		return nil, err
	}
	var names []string
	add := func(name string) {
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, rule := range slices.Concat(pages...) {
		if rule.Type == "required_status_checks" {
			for _, check := range rule.Parameters.Checks {
				add(check.Context)
			}
		}
	}
	// The branch shows its protection to anyone who may read it. The
	// protection endpoint itself wants an admin.
	output, err := c.run(ctx, repository, operation, nil, "api", "--method", "GET", "repos/"+repository+"/branches/"+url.PathEscape(base))
	if err != nil {
		return nil, err
	}
	var branch struct {
		Protection *struct {
			Checks *struct {
				Enforcement string   `json:"enforcement_level"`
				Contexts    []string `json:"contexts"`
				Checks      []struct {
					Context string `json:"context"`
				} `json:"checks"`
			} `json:"required_status_checks"`
		} `json:"protection"`
	}
	if err := decode(operation, output, &branch); err != nil {
		return nil, err
	}
	if branch.Protection != nil && branch.Protection.Checks != nil && branch.Protection.Checks.Enforcement != "off" {
		for _, name := range branch.Protection.Checks.Contexts {
			add(name)
		}
		for _, check := range branch.Protection.Checks.Checks {
			add(check.Context)
		}
	}
	return names, nil
}

func (c *Client) baseBranch(ctx context.Context, repository string, number int) (string, error) {
	const operation = "read pull request base"
	if err := validRepository(repository); err != nil {
		return "", err
	}
	output, err := c.run(ctx, repository, operation, nil, "pr", "view", strconv.Itoa(number), "--repo", repository, "--json", "baseRefName")
	if err != nil {
		return "", err
	}
	var pr struct {
		Base string `json:"baseRefName"`
	}
	if err := decode(operation, output, &pr); err != nil {
		return "", err
	}
	if pr.Base == "" {
		return "", &Error{Kind: ErrorMalformed, Operation: operation, Detail: "gh printed no baseRefName"}
	}
	return pr.Base, nil
}
