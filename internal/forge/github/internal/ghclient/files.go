package ghclient

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// graphql runs one GraphQL query on a repository, which it names as $owner
// and $name, with fields as its other string variables ("key=value"), and
// decodes the answer's data into target.
func (c *Client) graphql(ctx context.Context, repository, operation, query string, fields []string, target any) error {
	if err := validRepository(repository); err != nil {
		return err
	}
	owner, name, _ := strings.Cut(repository, "/")
	args := []string{"api", "graphql", "--method", "POST", "-f", "query=" + query, "-f", "owner=" + owner, "-f", "name=" + name}
	for _, field := range fields {
		args = append(args, "-f", field)
	}
	output, err := c.run(ctx, repository, operation, nil, args...)
	if err != nil {
		return err
	}
	var answer struct {
		Data json.RawMessage `json:"data"`
	}
	if err := decode(operation, output, &answer); err != nil {
		return err
	}
	return decode(operation, answer.Data, target)
}

// Blobs reads the commit ref names and, in the same query, the blob ID of
// each of paths that is a file there. commit is empty when ref names no
// commit.
func (c *Client) Blobs(ctx context.Context, repository, ref string, paths []string) (commit string, blobs map[string]string, err error) {
	const operation = "read blobs"
	query := strings.Builder{}
	query.WriteString("query($owner: String!, $name: String!, $ref: String!")
	fields := []string{"ref=" + ref}
	for i, path := range paths {
		fmt.Fprintf(&query, ", $p%d: String!", i)
		fields = append(fields, fmt.Sprintf("p%d=%s", i, path))
	}
	query.WriteString(") { repository(owner: $owner, name: $name) { object(expression: $ref) { ... on Commit { oid")
	for i := range paths {
		fmt.Fprintf(&query, " p%d: file(path: $p%d) { oid type }", i, i)
	}
	query.WriteString(" } } } }")
	var data struct {
		Repository *struct {
			Object map[string]json.RawMessage `json:"object"`
		} `json:"repository"`
	}
	if err := c.graphql(ctx, repository, operation, query.String(), fields, &data); err != nil {
		return "", nil, err
	}
	if data.Repository == nil || data.Repository.Object["oid"] == nil {
		return "", nil, nil
	}
	object := data.Repository.Object
	if err := decode(operation, object["oid"], &commit); err != nil {
		return "", nil, err
	}
	blobs = map[string]string{}
	for i, path := range paths {
		var entry *struct {
			OID  string `json:"oid"`
			Type string `json:"type"`
		}
		if found := object[fmt.Sprintf("p%d", i)]; found != nil {
			if err := decode(operation, found, &entry); err != nil {
				return "", nil, err
			}
		}
		if entry != nil && entry.Type == "blob" {
			blobs[path] = entry.OID
		}
	}
	return commit, blobs, nil
}

// File reads the text of the file at path in a commit. found is false when
// the commit has no file there.
func (c *Client) File(ctx context.Context, repository, commit, path string) (text []byte, found bool, err error) {
	const operation = "read file"
	const query = "query($owner: String!, $name: String!, $expression: String!) { repository(owner: $owner, name: $name) { object(expression: $expression) { ... on Blob { oid text isTruncated } } } }"
	var data struct {
		Repository *struct {
			Object *struct {
				OID         string  `json:"oid"`
				Text        *string `json:"text"`
				IsTruncated bool    `json:"isTruncated"`
			} `json:"object"`
		} `json:"repository"`
	}
	if err := c.graphql(ctx, repository, operation, query, []string{"expression=" + commit + ":" + path}, &data); err != nil {
		return nil, false, err
	}
	if data.Repository == nil || data.Repository.Object == nil || data.Repository.Object.OID == "" {
		return nil, false, nil
	}
	blob := data.Repository.Object
	switch {
	case blob.Text == nil:
		return nil, true, fmt.Errorf("%s at %s is not text", path, commit)
	case blob.IsTruncated:
		return nil, true, fmt.Errorf("%s at %s is too large to read", path, commit)
	}
	return []byte(*blob.Text), true, nil
}
