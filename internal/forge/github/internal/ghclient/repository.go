package ghclient

import (
	"context"
	"net/url"
)

// Public reports whether anyone may read a repository. An internal one, which
// an enterprise's members may read, is not public.
func (c *Client) Public(ctx context.Context, repository string) (bool, error) {
	const operation = "read repository"
	if err := validRepository(repository); err != nil {
		return false, err
	}
	output, err := c.run(ctx, repository, operation, nil, "api", "--method", "GET", "repos/"+repository)
	if err != nil {
		return false, err
	}
	var found struct {
		Private *bool `json:"private"`
	}
	if err := decode(operation, output, &found); err != nil {
		return false, err
	}
	return found.Private != nil && !*found.Private, nil
}

type Access struct {
	DefaultBranch string
	// Private is set for an internal repository too.
	Private   bool
	Protected bool
	// An admin can change settings, and so get around branch protection.
	Admin bool
}

func (c *Client) RepositoryAccess(ctx context.Context, repository string) (Access, error) {
	var access Access
	if err := validRepository(repository); err != nil {
		return access, err
	}
	output, err := c.run(ctx, repository, "read repository", nil, "api", "--method", "GET", "repos/"+repository)
	if err != nil {
		return access, err
	}
	var found struct {
		DefaultBranch string `json:"default_branch"`
		Private       bool   `json:"private"`
		Permissions   struct {
			Admin bool `json:"admin"`
		} `json:"permissions"`
	}
	if err := decode("read repository", output, &found); err != nil {
		return access, err
	}
	access.DefaultBranch, access.Private, access.Admin = found.DefaultBranch, found.Private, found.Permissions.Admin
	if access.DefaultBranch == "" {
		return access, &Error{Kind: ErrorMalformed, Operation: "read repository", Detail: "no default branch"}
	}
	output, err = c.run(ctx, repository, "read branch", nil, "api", "--method", "GET", "repos/"+repository+"/branches/"+url.PathEscape(access.DefaultBranch))
	if err != nil {
		return access, err
	}
	var branch struct {
		Protected bool `json:"protected"`
	}
	if err := decode("read branch", output, &branch); err != nil {
		return access, err
	}
	access.Protected = branch.Protected
	return access, nil
}
