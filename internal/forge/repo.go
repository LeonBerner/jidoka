package forge

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// GitHubHost is the host a bare owner/name lives on.
const GitHubHost = "github.com"

var (
	segmentPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)
	hostPattern    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+(:[0-9]{1,5})?$`)
)

// RepoRef names a repository on a forge. Its String form is what tickets,
// config and source keys store: owner/name on github.com, host/owner/name
// anywhere else.
type RepoRef struct {
	Host  string
	Owner string
	Name  string
}

// ParseRepo reads owner/name (on github.com), host/owner/name, or an http(s)
// URL to a repository. A trailing ".git" or "/" is dropped. Owner and name keep
// their case; the host is lowercased.
func ParseRepo(text string) (RepoRef, error) {
	raw := text
	text = strings.TrimSpace(text)
	isURL := false
	if scheme, rest, ok := strings.Cut(text, "://"); ok {
		if scheme != "https" && scheme != "http" {
			return RepoRef{}, fmt.Errorf("%q is not a repository like owner/name", raw)
		}
		parsed, err := url.Parse(scheme + "://" + rest)
		if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			return RepoRef{}, fmt.Errorf("%q is not a repository like owner/name", raw)
		}
		text, isURL = parsed.Host+parsed.Path, true
	}
	text = strings.TrimSuffix(strings.TrimSuffix(text, "/"), ".git")
	parts := strings.Split(text, "/")
	var ref RepoRef
	switch len(parts) {
	case 2:
		if isURL {
			return RepoRef{}, fmt.Errorf("%q is not a repository like owner/name", raw)
		}
		ref = RepoRef{Host: GitHubHost, Owner: parts[0], Name: parts[1]}
	case 3:
		ref = RepoRef{Host: strings.ToLower(parts[0]), Owner: parts[1], Name: parts[2]}
	default:
		return RepoRef{}, fmt.Errorf("%q is not a repository like owner/name", raw)
	}
	if !hostPattern.MatchString(ref.Host) || !validSegment(ref.Owner) || !validSegment(ref.Name) {
		return RepoRef{}, fmt.Errorf("%q is not a repository like owner/name", raw)
	}
	return ref, nil
}

// ValidHost reports whether host is a lowercase host name, with an optional
// port, that a RepoRef may name.
func ValidHost(host string) bool { return hostPattern.MatchString(host) }

func validSegment(segment string) bool {
	return segmentPattern.MatchString(segment) && !strings.Contains(segment, "..")
}

// ParseGitHubRepo is ParseRepo for a setting that only names GitHub
// repositories, written as owner/name.
func ParseGitHubRepo(text string) (RepoRef, error) {
	ref, err := ParseRepo(text)
	if err != nil {
		return RepoRef{}, err
	}
	if ref.Host != GitHubHost || ref.String() != text {
		return RepoRef{}, fmt.Errorf("%q is not a GitHub repository like owner/name", text)
	}
	return ref, nil
}

// String is owner/name on github.com and host/owner/name elsewhere, so it
// parses back to the same RepoRef.
func (r RepoRef) String() string {
	if r.Host == GitHubHost {
		return r.Path()
	}
	return r.Host + "/" + r.Path()
}

// ForgeName is what people call the repository's forge: GitHub, or the
// host.
func (r RepoRef) ForgeName() string {
	if r.Host == GitHubHost {
		return "GitHub"
	}
	return r.Host
}

// Path is owner/name, without the host.
func (r RepoRef) Path() string { return r.Owner + "/" + r.Name }
