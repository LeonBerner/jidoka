package runnerv1

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// DefaultBaseRef is the remote tracking ref used when a job targets the
	// repository's default branch.
	DefaultBaseRef = "origin/HEAD"

	maxBaseBranchBytes = 255
)

// BaseRef returns the remote tracking ref for baseBranch, or DefaultBaseRef
// ("origin/HEAD") when baseBranch is empty.
func BaseRef(baseBranch string) string {
	if baseBranch == "" {
		return DefaultBaseRef
	}
	return "origin/" + baseBranch
}

var fullCommitSHA = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// IsFullCommitSHA says whether sha is a full SHA-1 or SHA-256 commit name in
// lowercase hex, as git rev-parse prints it.
func IsFullCommitSHA(sha string) bool { return fullCommitSHA.MatchString(sha) }

// ValidateBaseSHA validates an optional commit a job starts from in place of
// its base branch's tip. It must be a full commit SHA, as IsFullCommitSHA
// says.
func ValidateBaseSHA(sha string) error {
	if sha == "" || IsFullCommitSHA(sha) {
		return nil
	}
	return fmt.Errorf("base commit %q is not a full commit SHA", sha)
}

// ValidateStartSHA validates the optional commit that a forked job's branch
// starts from, which must be a full commit name as ValidateBaseSHA says.
func ValidateStartSHA(sha string) error {
	if sha == "" || IsFullCommitSHA(sha) {
		return nil
	}
	return fmt.Errorf("start commit %q is not a full commit SHA", sha)
}

// ValidateHeadSHA validates the optional pull request head a merge gate run
// judges, which must be a full commit name as ValidateBaseSHA says.
func ValidateHeadSHA(sha string) error {
	if sha == "" || IsFullCommitSHA(sha) {
		return nil
	}
	return fmt.Errorf("pull request head %q is not a full commit SHA", sha)
}

// RunBaseRef is what a run's steps branch from and diff against: the commit
// the job starts from when it has one, and else BaseRef(baseBranch).
func RunBaseRef(baseBranch, baseSHA string) string {
	if baseSHA != "" {
		return baseSHA
	}
	return BaseRef(baseBranch)
}

// ValidateBaseBranch validates an optional git branch name for base_branch.
// An empty string is valid and means the repository's default branch.
func ValidateBaseBranch(name string) error {
	if name == "" {
		return nil
	}
	if len(name) > maxBaseBranchBytes {
		return fmt.Errorf("base_branch must be at most %d bytes", maxBaseBranchBytes)
	}
	if !utf8.ValidString(name) {
		return errors.New("base_branch must be valid UTF-8")
	}
	if strings.HasPrefix(name, "-") {
		return errors.New("base_branch must not start with '-'")
	}
	if name == "@" || name == "HEAD" {
		return fmt.Errorf("base_branch %q is not a valid git branch name", name)
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.Contains(name, "//") {
		return fmt.Errorf("base_branch %q is not a valid git branch name", name)
	}
	if strings.Contains(name, "..") {
		return errors.New("base_branch must not contain '..'")
	}
	if strings.Contains(name, "@{") {
		return errors.New("base_branch must not contain '@{'")
	}
	if strings.HasSuffix(name, ".") {
		return fmt.Errorf("base_branch %q must not end with '.'", name)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return errors.New("base_branch must not contain control characters")
		}
		if unicode.IsSpace(r) {
			return errors.New("base_branch must not contain whitespace")
		}
		switch r {
		case '~', '^', ':', '?', '*', '[', '\\':
			return fmt.Errorf("base_branch %q contains invalid git ref character %q", name, r)
		}
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, ".lock") {
			return fmt.Errorf("base_branch %q is not a valid git branch name", name)
		}
	}
	return nil
}
