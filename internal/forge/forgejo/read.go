package forgejo

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/platform/redirect"
)

const readHeaderTimeout = 5 * time.Minute

// readable are the API paths of a repository that Tsune passes on. A * is one
// part and ** is one part or more. The bot can write, so Forgejo shows it more
// than a reader sees. What names other repositories or needs more than read
// access, such as a timeline or a draft release, must stay out of the list.
var readable = [][]string{
	{},
	{"branches"}, {"branches", "**"},
	{"commits"}, {"commits", "*", "status"}, {"commits", "*", "statuses"}, {"commits", "*", "pull"},
	{"compare", "**"},
	{"contents"}, {"contents", "**"}, {"raw", "**"}, {"media", "**"},
	{"git", "commits", "*"}, {"git", "trees", "*"}, {"git", "blobs", "*"}, {"git", "refs"}, {"git", "refs", "**"},
	{"issues"}, {"issues", "*"}, {"issues", "comments", "*"}, {"issues", "*", "comments"}, {"issues", "*", "labels"},
	{"labels"}, {"labels", "*"}, {"languages"}, {"milestones"}, {"milestones", "*"},
	{"pulls"}, {"pulls", "*"}, {"pulls", "*", "commits"}, {"pulls", "*", "files"},
	{"pulls", "*", "reviews"}, {"pulls", "*", "reviews", "*"}, {"pulls", "*", "reviews", "*", "comments"},
	{"statuses", "*"}, {"tags"}, {"tags", "**"}, {"topics"},
}

func fits(pattern, parts []string) bool {
	for i, want := range pattern {
		switch {
		case want == "**":
			return len(parts) > i
		case i >= len(parts), want != "*" && want != parts[i]:
			return false
		}
	}
	return len(parts) == len(pattern)
}

// sentOn are the headers of a read that reach Forgejo. Its Sudo header, which
// names another account to act as, is not one.
var sentOn = []string{"Accept", "Accept-Encoding", "Content-Encoding", "Content-Type", "Git-Protocol", "If-None-Match", "Range"}

func newReadClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true
	transport.ResponseHeaderTimeout = readHeaderTimeout
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (f *Forge) ReadThrough(ctx context.Context, repo forge.RepoRef, read forge.Read) (*http.Response, error) {
	address, err := f.readAddress(repo, read)
	if err != nil {
		return nil, err
	}
	var body io.Reader
	if read.Method == http.MethodPost {
		body = read.Body
	}
	request, err := http.NewRequestWithContext(ctx, read.Method, address, body)
	if err != nil {
		return nil, err
	}
	for _, name := range sentOn {
		if values := read.Header.Values(name); len(values) > 0 {
			request.Header[name] = slices.Clone(values)
		}
	}
	if read.Git {
		request.SetBasicAuth(f.options.Handle, f.options.Token)
	} else {
		request.Header.Set("Authorization", "token "+f.options.Token)
	}
	response, err := f.reads.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, forge.Classify(forge.Transient, fmt.Errorf("reach Forgejo: %w", redirect.Cause(err)))
	}
	switch status := response.StatusCode; {
	case status == http.StatusUnauthorized, status == http.StatusForbidden, status >= 500, status >= 300 && status < 400 && status != http.StatusNotModified:
		response.Body.Close()
		return nil, classify(status, nil)
	}
	return response, nil
}

func (f *Forge) readAddress(repo forge.RepoRef, read forge.Read) (string, error) {
	if read.Git {
		base := "https://" + f.options.Host
		if root, ok := strings.CutSuffix(strings.TrimRight(f.options.APIURL, "/"), "/api/v1"); ok {
			base = root
		}
		address := base + "/" + repo.Owner + "/" + repo.Name + ".git/"
		switch {
		case read.Method == http.MethodGet && read.Path == "info/refs" && slices.Equal(read.Query["service"], []string{"git-upload-pack"}):
			return address + "info/refs?service=git-upload-pack", nil
		case read.Method == http.MethodPost && read.Path == "git-upload-pack":
			return address + "git-upload-pack", nil
		}
		return "", forge.ErrNotARead
	}
	var parts []string
	if read.Path != "" {
		parts = strings.Split(read.Path, "/")
	}
	odd := func(part string) bool {
		return part == "" || part == "." || part == ".." || strings.ContainsAny(part, "\\\x00")
	}
	fitting := func(pattern []string) bool { return fits(pattern, parts) }
	if read.Method != http.MethodGet || slices.ContainsFunc(parts, odd) || !slices.ContainsFunc(readable, fitting) {
		return "", forge.ErrNotARead
	}
	query := url.Values{}
	for name, values := range read.Query {
		switch strings.ToLower(name) {
		case "sudo", "token", "access_token":
			return "", forge.ErrNotARead
		}
		query[name] = values
	}
	address := f.client.api + repoPath(repo)
	if len(parts) > 0 {
		address += "/" + escapePath(read.Path)
	}
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	return address, nil
}
