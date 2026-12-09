package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// GitHubAPI is GitHub's REST API, where an invite's login is looked up.
const GitHubAPI = "https://api.github.com"

// GitHubAccount is a person on GitHub. The numeric ID never changes. The
// login is the name its owner has now: they can change it, and someone else can
// take the old one, so only the ID says who a person is.
type GitHubAccount struct {
	ID    string
	Login string
}

// ErrNoGitHubAccount means GitHub has no account with the login.
var ErrNoGitHubAccount = errors.New("GitHub has no account with that login")

// FindGitHubAccount asks GitHub's REST API at api which account has login now.
func FindGitHubAccount(ctx context.Context, client *http.Client, api, login string) (GitHubAccount, error) {
	login = strings.TrimPrefix(strings.TrimSpace(login), "@")
	if login == "" || strings.ContainsAny(login, " \t\r\n/") {
		return GitHubAccount{}, fmt.Errorf("%w: %q is not a login", ErrNoGitHubAccount, login)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(api, "/")+"/users/"+url.PathEscape(login), nil)
	if err != nil {
		return GitHubAccount{}, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	response, err := client.Do(request)
	if err != nil {
		return GitHubAccount{}, fmt.Errorf("look up GitHub account %q: %w", login, err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return GitHubAccount{}, fmt.Errorf("%w: %q", ErrNoGitHubAccount, login)
	}
	if response.StatusCode != http.StatusOK {
		return GitHubAccount{}, fmt.Errorf("look up GitHub account %q: GitHub answered %s", login, response.Status)
	}
	var found struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&found); err != nil || found.ID <= 0 || found.Login == "" {
		return GitHubAccount{}, fmt.Errorf("look up GitHub account %q: GitHub's answer names no account", login)
	}
	return GitHubAccount{ID: strconv.FormatInt(found.ID, 10), Login: found.Login}, nil
}
